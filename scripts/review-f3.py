"""Recheck the recorded amd64 evidence against Git and the versioned budgets."""
import argparse
import hashlib
import io
from pathlib import Path
import re
import runpy
import subprocess
import tarfile

import jsonschema

ROOT = Path(__file__).resolve().parents[1]
F3 = runpy.run_path(str(ROOT / 'scripts/verify-f3.py'))
F2 = F3['f2']
LOAD = runpy.run_path(str(ROOT / 'tests/f3/processors.py'))
check, read, sha = (F3[k] for k in ('check', 'read', 'sha'))
BUDGET = read(F3['F3'])
WEB = ROOT / 'tests/f2/web-v1.json'
F1 = ROOT / 'tests/f1/budgets.json'


def sources(commit):
    """Read Git objects only. Never extract or run anything in the report."""
    check(re.fullmatch('[a-f0-9]{40}', commit), 'candidate commit')
    inputs = ['go.mod', 'go.sum', 'package.json', '.gitattributes', '.github/workflows',
              'cmd', 'internal', 'sdk', 'web', 'examples', 'scripts', 'tests', 'docs/contracts',
              'prototypes/f0/requirements.txt']
    docs = ['docs/' + p + '.md' for p in ('implementation-plan', 'acceptance-spec',
            'architecture-constraints', 'detailed-design/core', 'detailed-design/web',
            'detailed-design/data-execution', 'f1-acceptance', 'f1-acceptance.zh-CN')]
    raw = subprocess.check_output(['git', 'archive', '--format=tar', commit, '--', *inputs, *docs],
                                  cwd=ROOT)
    with tarfile.open(fileobj=io.BytesIO(raw)) as archive:
        hashes = {f.name: hashlib.sha256(archive.extractfile(f).read()).hexdigest()
                  for f in archive if f.isfile()}
    return hashes, {k:v for k,v in hashes.items() if k not in docs}


def passed(result, required=()):
    check(not result['skipped'] and len(result['passed']) == result['passed_including_subtests']
          and result['required'] and set(required) <= set(result['required']) <= set(result['passed']),
          'missing or skipped tests')


def latency(row, thresholds):
    check(row['errors'] == 0 and 0 < row['p50_ms'] <= row['p95_ms'] <= row['p99_ms']
          and row['p95_ms'] <= thresholds['p95_ms'] and row['p99_ms'] <= thresholds['p99_ms'],
          'latency or errors')


def workspace(r, windows):
    lock = read(WEB)
    check(r['schema'] == 'fons.f2-report/v1' and r['web_v1_sha256'] == sha(WEB)
          and r['budget_sha256'] == sha(ROOT / 'tests/f2/budget.json')
          and r['artifacts'] == lock['artifacts'] and r['sdk_tests'] == lock['sdk_cases']
          and set(r['browser']) == {'web', 'sqlite', 'postgres'}, 'F2 summary')
    passed(r['unit'])
    F2['check_web_writer'](r, windows)
    passed(r['browser_tests'], ['TestNativeBrowser/'+k for k in r['browser']])
    for key, result in r['browser'].items():
        F2['check_browser'](result, lock, key, r['system'])
        check(result['passed'] and result['runtime'] == r['artifacts']['web'] and
              all(result[k] == r['artifacts']['examples/web/'+k] for k in ('editor','inspector')), key)
    if windows:
        return
    cache = ['TestUpdatePresent', 'TestPausedRedisCommit', 'TestCacheOpening',
             'TestDisplayWarmup/sqlite', 'TestDisplayWarmup/postgres',
             'TestFirstProjection/sqlite', 'TestFirstProjection/postgres',
             'TestInterruptedProjection/sqlite', 'TestInterruptedProjection/postgres',
             'TestConcurrentProjection/sqlite', 'TestConcurrentProjection/postgres']
    passed(r['unit'], [*cache, *F2['REDIS_LOG_TESTS']])
    pause = [row['result'] for row in r['unit']['observations'] if row['test'] == 'TestPausedRedisCommit']
    match = re.fullmatch(r'A09-05 pause_ms=2000 committed_us=(\d+) budget_ms=25 revision=2', pause[0]) if len(pause) == 1 else None
    check(match and 0 < int(match[1]) < 150000, 'missing bounded cache response')
    smoke(r['smoke'], r['budget_sha256'])


def smoke(profiles, digest, expected=None):
    budget = read(ROOT / 'tests/f2/budget.json')['smoke']
    plan = [(c,i+1) for c in budget['concurrency'] for i in range(budget['repetitions'])]
    if expected is None:
        expected = {'web','sqlite-local','postgres-local','sqlite-web','postgres-web'}
    check(set(profiles) == expected, 'incomplete load profiles')
    for name, s in profiles.items():
        check(s['budget_sha256'] == digest and s['profile'] == name and s['passed']
              and s['initial_records'] == budget['initial_records']
              and s['committed'] == len(plan)*(budget['warmup_requests']+budget['measured_requests'])
              and s['remaining_workers'] == 0 and s['shutdown_ms'] <= budget['shutdown_ms']
              and 0 < s['peak_host_rss_bytes'] <= budget['peak_host_rss_mib'] << 20
              and s['growth_bytes'] <= budget['disk_growth_mib'] << 20, name)
        for (c,i), row in zip(plan, s['measured'], strict=True):
            check((row['concurrency'], row['repetition']) == (c,i) and row['ops_per_second'] > 0
                  and row['count'] == budget['measured_requests']
                  and 0 < row['elapsed_s'] <= budget['max_run_seconds']
                  and row['ops_per_second'] == row['count'] / row['elapsed_s'], name)
            latency(row, budget)
        if name != 'web':
            e = s['execution']
            check(e['event_effects'] == str(s['committed']) and e['task_effects'] == '1'
                  and e['worker_errors'] == e['active_tasks'] == '0', 'missing effects')


def standalone(r, previous, measured, candidate):
    # The post-measurement fix changes the projection tests. The deployed
    # binaries and the standalone load driver must be identical.
    order = ['previous', 'candidate', 'candidate', 'previous']
    order += order[2:] + order[:2]
    check(r['schema'] == 'fons.workspace-standalone/v1' and r['complete'] is True
          and r['platform'] == 'linux/amd64' and r['go'] == '1.26.0' and r['tags'] == 'fons_web,fons_data'
          and r['go_test_sha256'] == sha(ROOT/'tests/f2/smoke_test.go')
          and measured['commit'] == '210a388d5aeba1227a1e167a626811c24e928ee4'
          and measured['binaries'] == candidate['binaries']
          and r['order'] == [row['build'] for row in r['runs']] == order,
          'standalone inputs')
    for name, native in [('previous', previous), ('candidate', measured)]:
        check(native['verdict'] == 'passed' and native['system'] == 'linux'
              and r['commits'][name] == native['commit'] and r['artifacts'] == native['artifacts']
              and r['command'] == native['commands'][-1]['argv']
              and r['budget_sha256'] == native['budget_sha256'] == candidate['budget_sha256']
              and r['binaries'][name] == {k: native['binaries'][k]['sha256'] for k in ('web','data','full')},
              'standalone binary or budget')
    for row in r['runs']:
        check(row['exit'] == 0 and row['seconds'] > 0 and row['started_at'] < row['finished_at']
              and re.fullmatch('[0-9a-f]{64}', row['log_sha256']), 'standalone process')
        smoke(row['profiles'], r['budget_sha256'])


def processors(folder, base, p, windows):
    LOAD['F2A']['abi'].review_invocations(p['invocation_costs'])
    thresholds = read(F1)['thresholds']
    work = read(F1)['workload']
    check(p['budget_sha256'] == sha(ROOT / 'tests/f2a/budgets.json') and
          p['recovery']['legacy_f2a_upgrade_and_rollback'] and p['recovery']['legacy_f2a_receipt_replayed']
          and p['tests_passed_including_subtests'] >= len(p['required_tests']) > 0
          and p['budget_runs'] == len(p['repeat_performance'])+1 >= 3, 'F2a summary')
    sets = [p['performance'], *p['repeat_performance']]
    for trial in sets:
        check(trial['thresholds'] == thresholds and trial['workload'] == work and
              trial['release_pins'] == sets[0]['release_pins'] and
              set(trial['runs']) == set(LOAD['CHAIN']), 'processor profile')
        for key, row in trial['runs'].items():
            latency(row, thresholds)
            check(row['passed'] and row['providers'] == LOAD['CHAIN'][key] and
                  row['records'] == row['receipts'] == work['measured_commands']+work['warmup_commands']
                  and row['max_rss_kib'] <= thresholds['max_rss_kib'] and
                  row['throughput_per_second'] >= thresholds['throughput_per_second'], key)
    if not windows:
        path = folder / 'f1-metrics.json'
        check(base['metrics_sha256'] == sha(path) and read(path)['passed'] and
              read(path)['budgets_sha256'] == p['default_go_client']['budgets_sha256'] == sha(F1)
              and len(p['default_go_client']['runs']) == 7, 'F1 metrics')
        for row in [read(path), *p['default_go_client']['runs']]:
            latency(row, thresholds)
            check(row['max_rss_kib'] <= thresholds['max_rss_kib'] and
                  row['throughput_per_second'] >= thresholds['throughput_per_second'], 'F1 budget')


def recovery(folder, r, p, windows, extended, inputs):
    # Old workspaces recorded no volume. Bind the new requirement to the
    # measured source inventory so removing the observation cannot bypass it.
    if windows and 'scripts/ci_workspace_storage.py' in inputs:
        F3['STORAGE']['validate'](r.get('lifecycle_storage'))
    else:
        check('lifecycle_storage' not in r, 'unexpected Windows lifecycle storage')
    old = read(ROOT / 'docs/evidence/f2/amd64-20261223' / (folder.name+'.json'))
    locks = {k:v for k,v in inputs.items() if k.endswith('/package-lock.json') or k in ('go.mod','go.sum')}
    check(r['schema'] == 'fons.f3-report/v1' and r['mode'] == ('extended' if extended else 'standard')
          and r['budget_sha256'] == sha(F3['F3']) and r['backup_contract_sha256'] == sha(F3['SCHEMA'])
          and r['previous'] == BUDGET['previous'] == old['commit']
          and r['binaries']['default'] == p['binaries']['default'] == old['binaries']['default']
          and r['binaries']['previous']['sha256'] == old['binaries']['full']['sha256']
          and r['binaries']['full']['sha256'] == p['binaries']['full']['sha256']
          and all(r[k] == p[k] for k in ('arch','go','system','services','specifications','sources_sha256'))
          and r['dependency_locks'] == locks and r['f2_sha256'] == sha(folder/'f2.json'), 'recovery inputs')
    expected = {k + ('-extended' if extended else '') for k in ('sqlite','postgres')}
    check(set(r['lifecycles']) == expected, 'missing lifecycle')
    for key, row in r['lifecycles'].items():
        F3['check_life'](row, key, BUDGET, extended, windows)
    F3['check_peer'](r, p, inputs)
    F3['check_http_restart'](r, p)
    if extended:
        return
    if 'tests/f4/go-preview.json' in inputs:
        pin = inputs['tests/f4/go-preview.json']
        api = [c for c in r['commands'] if c['name'] == 'sdk-api']
        check(r['go_api_sha256'] == pin and len(api) == 1 and api[0]['cwd'] == 'candidate'
              and api[0]['exit_code'] == 0 and api[0]['argv'][1:] == ['run', '-mod=readonly', './tests/f4/api']
              and api[0]['sha256'] == hashlib.sha256(('Go preview API ' + pin + '\n').encode()).hexdigest(),
              'native Go preview API')
    # Apply new requirements only to the source revisions that shipped them.
    grouped = 'internal/core/write_group.go' in inputs
    reconciliation = 'internal/workspace/group_reconcile_test.go' in inputs
    pressure = 'internal/storage/postgres/commit_pressure_test.go' in inputs
    stalled = 'internal/storage/postgres/commit_pressure.go' in inputs
    backend_exit = 'internal/workspace/recovery_backend_test.go' in inputs
    cycle_evidence = 'internal/workspace/endurance_wait_test.go' in inputs
    statement_deadlines = 'internal/storage/postgres/deadline_test.go' in inputs
    passed(r['maintenance'], F3['cases'](windows, grouped=grouped, reconciliation=reconciliation,
                                         pressure=pressure, stalled=stalled, backend_exit=backend_exit,
                                         cycle_evidence=cycle_evidence, statement_deadlines=statement_deadlines)[1])
    if reconciliation:
        F3['check_group_reconciliation'](r['maintenance']['observations'], stalled=stalled)
    F3['check_cache_observations'](r['maintenance']['observations'], windows)
    F3['check_stalled_publication'](r['maintenance']['observations'], windows, grouped=grouped, stalled=stalled)
    waits = [(v['test'], v['result']) for v in r['maintenance']['observations']
             if v['result'].startswith('A10 interrupted ')]
    check(sorted(waits) == [(f'TestInterruptedPublisher/{mode}',
                             f'A10 interrupted mode={mode} blocked=2 permits=0 prior=1 confirmed=3')
                            for mode in ('cancel', 'disconnect')], 'interrupted publication')
    passed(r['cli'], ['TestNativeUpgrade/sqlite','TestNativeUpgrade/postgres'] +
           ([] if windows else ['TestNativeSignal']))
    F3['check_queue'](r['pressure'], BUDGET['queue'])
    F3['check_stop'](r['shutdown'], windows)
    validator = jsonschema.Draft202012Validator(read(F3['SCHEMA']), format_checker=jsonschema.FormatChecker())
    if windows:
        F3['check_service'](folder, r['shutdown'], r['binaries'], p['artifacts']['web'], validator)
    for driver in ('sqlite','postgres'):
        F3['check_upgrade'](r['upgrade'][driver], folder, driver, windows, r['binaries'], validator,
                            rotation='tests/f3/rotated_keys_test.go' in inputs)


def platform(folder, commit, original, inputs):
    system = folder.name
    windows = system == 'windows'
    native = 'win32' if windows else 'linux'
    go = 'go version go' + BUDGET['platform']['go'] + ' ' + system + '/amd64'
    base, proc, app = (read(folder / (k+'.json')) for k in ('f1','f2a','f2'))
    check(base['base_commit'] == commit and not base['dirty'] and base['environment']['os'] == native
          and base['environment']['go'] == go and base['sources'] and
          all(original[k] == v for k,v in base['sources'].items()) and base['tests']['passed'] > 0
          and base['tests']['skipped'] == base['tests']['failed'] == 0, 'default Host')
    check(proc['system'] == native and proc['sources_sha256'] == sha(folder.parent/'processor-sources.json')
          and app['system'] == system and app['sources_sha256'] == sha(folder.parent/'sources.json')
          and all(original['docs/'+p] == v for p,v in app['specifications'].items())
          and all(proc['binaries']['default'][k] == app['binaries']['default'][k]
                  for k in ('bytes','sha256','packages_sha256')), 'source or binary mismatch')
    processors(folder, base, proc, windows)
    workspace(app, windows)
    reports = [base, proc, app]
    for extended in ([False] if windows else [False, True]):
        suffix = '-extended.json' if extended else '.json'
        load, restore = (read(folder / (k+suffix)) for k in ('processors','f3'))
        check(load['f2a_sha256'] == sha(folder/'f2a.json') and load['system'] == system
              and load['mode'] == ('extended' if extended else 'short')
              and load['release_pins'] == proc['performance']['release_pins']
              and all(load[k] == proc[k] for k in ('sources_sha256','go','binaries')), 'processor inputs')
        LOAD['validate'](load)
        recovery(folder, restore, app, windows, extended, inputs)
        reports.extend([load, restore])
    for r in reports:
        check(r['verdict'] == 'passed' and (r is base or (r['commit'] == commit and r['go'] == go))
              and all(cmd['exit_code'] == 0 for cmd in r.get('commands', [])), 'candidate or command')
    return proc['performance']['release_pins']


def negative_checks(folder, inputs):
    # Exercise inner validators as well as file hashes. Each test gets a fresh
    # document from disk. All mutations remain in memory.
    cases = [
        ('f2a.json', ('invocation_costs','wasm3','rows',0,'calls_per_second'), 1.0),
        ('f2a.json', ('invocation_costs','wasm1','rows',0,'errors'), 1),
        ('f2a.json', ('invocation_costs','go1','passed'), False),
        ('processors.json', ('clock','resolution_seconds'), .016),
        ('processors.json', ('profiles','builtin','requests',0,'wave_accepted'), []),
        ('processors.json', ('profiles','single','requests',-1,'retried'), -1),
        ('processors.json', ('profiles','pipeline','oversized','65536'), 'other'),
        ('processors.json', ('profiles','single','after_replay','checked_intents'), 0),
        ('processors.json', ('profiles','builtin','requests',1,'timing','slowest_wave'), 0),
        ('processors.json', ('receipt_controls',), []),
        ('processors-extended.json', ('profiles','pipeline','lifecycle','idle',2,'peak_kib'), 0),
        ('processors-extended.json', ('profiles','pipeline','lifecycle','unique_generations'), 1),
        ('f2.json', ('browser','web','notification','p95_ms'), 0),
        ('f2.json', ('unit','observations'), []),
        ('f2.json', ('web_writer','required'), []),
        ('f2.json', ('web_writer','skipped'), ['TestWebWriterReplay']),
        ('f2.json', ('web_writer','passed'), []),
        ('f2.json', ('smoke','sqlite-local','measured',0,'errors'), 1),
        ('f3.json', ('lifecycles','sqlite','request_clock','source'), 'unknown'),
        ('f3-extended.json', ('lifecycles','postgres-extended','request_clock','ticks_per_second'), 1000),
        ('f3.json', ('lifecycles','sqlite','cycle_us'), []),
        ('f3.json', ('lifecycles','postgres','cycle_us',0,0), 0),
        ('f3-extended.json', ('lifecycles','sqlite-extended','cycle_us',0,0), 1000001),
        ('f3-extended.json', ('lifecycles','postgres-extended','cycle_us',-1,-1), 1000001),
        ('f3.json', ('pressure',0,'remaining'), 1),
        ('f3.json', ('shutdown','task_effects'), '2'),
        ('f3.json', ('upgrade','sqlite','independent_pin'), False),
        ('f3.json', ('upgrade','postgres','checked_publication'), False),
        ('f3.json', ('upgrade','postgres','unavailable_facts_checked'), False),
        ('f3.json', ('upgrade','sqlite','quiet_cache_fallback'), False),
        ('f3.json', ('upgrade','postgres','used_copy_blocked'), False),
        ('f3.json', ('upgrade','postgres','manifest_v1'), 'sha256:'+'0'*64),
        ('f3-extended.json', ('lifecycles','sqlite-extended','idle_growth_per_minute','rss_mib'), -999),
        ('f3-extended.json', ('lifecycles','postgres-extended','after_cleanup','records'), 1),
    ]
    evidence = read(folder/'f3.json')['maintenance']['observations']
    for section in ('cache','display'):
        i = next(i for i,row in enumerate(evidence) if row['result'].startswith(f'A09 {section} '))
        cases.append(('f3.json', ('maintenance','observations',i,'result'), f'A09 {section} missing'))
    i = next(i for i,row in enumerate(evidence) if row['result'].startswith('A12 stall '))
    for field in ('refilled=16', 'final=36', 'reads_us='):
        original = evidence[i]['result']
        cases.append(('f3.json', ('maintenance','observations',i,'result'), original.replace(field, 'missing')))
    for i, row in enumerate(evidence):
        if row['result'].startswith('A10 group '):
            cases.append(('f3.json', ('maintenance','observations',i,'result'),
                          re.sub(r'found=\d+', 'found=1', row['result'])))
        if row['result'].startswith('A12 commits '):
            cases.append(('f3.json', ('maintenance','observations',i,'result'),
                          re.sub(r'physical=\d+', 'physical=34', row['result'])))
            cases.append(('f3.json', ('maintenance','observations',i,'result'),
                          re.sub(r'largest=\d+', 'largest=7', row['result'])))
    if 'key_recovery' in read(folder/'f3.json')['upgrade']['postgres']:
        cases.extend([('f3.json', ('upgrade','postgres','key_recovery','versions'), ['test.v1', 'test.v1']),
                      ('f3.json', ('upgrade','sqlite','key_recovery','matched_receipts'), 1)])
    commands = read(folder/'f2.json')['commands']
    pos = next(i for i, cmd in enumerate(commands) if cmd['name'] == 'web-writer')
    cases.append(('f2.json', ('commands',pos,'argv'), ['go','test','-tags','fons_web,fons_data']))
    cases.append(('f2.json', ('commands',pos,'cwd'), 'web'))
    pos = next(i for i, cmd in enumerate(read(folder/'f3.json')['commands']) if cmd['name'] == 'http-restart')
    cases.extend([
        ('f3.json', ('peer','sha256','fons'), '0'*64),
        ('f3.json', ('peer','sha256','native.py'), '0'*64),
        ('f3.json', ('peer','sha256','peer.py'), '0'*64),
        ('f3.json', ('peer','trials',0,'peer_phases'), []),
        ('f3.json', ('peer','trials',1,'interrupted'), 'left'),
        ('f3.json', ('peer','trials',1,'foreign_rejections'), 0),
        ('f3.json', ('peer','trials',1,'peer_receipts'), 6),
        ('f3.json', ('peer','trials',1,'recovered_receipts'), 2),
        ('f3.json', ('commands',pos,'argv'), ['go','test','./tests/f2']),
        ('f3.json', ('http_restart','programs','web'), '0'*64),
        ('f3.json', ('http_restart','tests','skipped'), ['TestNativeHTTPRestart/web']),
        ('f3.json', ('http_restart','tests','required'), []),
        ('f3.json', ('http_restart','profiles','web','rounds',0,'success_headers'), 0),
        ('f3.json', ('http_restart','profiles','sqlite','rounds',1,'committed'), 32),
        ('f3.json', ('http_restart','profiles','postgres','rounds',2,'retried'), 0),
        ('f3.json', ('http_restart','profiles','sqlite','rounds',1,'effects','events'), '1'),
        ('f3.json', ('http_restart','profiles','postgres','rounds',2,'effects','tasks'), '2'),
        ('f3.json', ('http_restart','profiles','postgres','rounds',0,'effects','fact_revision'), '2'),
        ('f3.json', ('http_restart','profiles','postgres','rounds',1,'cut'), 1),
        ('f3.json', ('http_restart','profiles','sqlite','records'), 10096),
        ('f3.json', ('http_restart','profiles','web','data'), True),
        ('f3.json', ('http_restart','profiles','web','shutdown_ms'), 5001),
    ])
    recovery_tests = read(folder/'f3.json')['maintenance']['required']
    if 'internal/storage/postgres/deadline_test.go' in inputs:
        for name in ('TestPrecommitDeadline', 'TestExpiredStatementRollback', 'TestProbeCapacity',
                     'TestApplicationPoolReturn',
                     'TestApplicationPoolReturn/closed', 'TestApplicationPoolReturn/transaction'):
            cases.append(('f3.json', ('maintenance','required'), [t for t in recovery_tests if t != name]))
    if 'internal/workspace/endurance_wait_test.go' in inputs:
        cases.append(('f3.json', ('maintenance','required'),
                      [t for t in recovery_tests if t != 'TestCycleFailureEvidence']))
        cycle = read(folder/'f3.json')['lifecycles']['sqlite']
        for field in ('violation', 'load_outcomes', 'cycle_snapshot'):
            cases.append(('f3.json', ('lifecycles','sqlite'), {**cycle, field: {}}))
    if 'tests/f4/go-preview.json' in inputs:
        cases.append(('f3.json', ('go_api_sha256',), '0'*64))
        cases.append(('f3.json', ('maintenance','required'),
                      [t for t in recovery_tests if t != 'TestRepositoryParameters']))
        web = read(folder/'f2.json')['web_writer']['required']
        cases.append(('f2.json', ('web_writer','required'), [t for t in web if t not in F2['READER_TESTS']]))
    cases.append(('f3.json', ('maintenance','required'),
                  [t for t in recovery_tests if t != 'TestConcurrentRecordReplay/sqlite-attached']))
    required = read(folder/'f2.json')['unit']['required']
    for test in sorted(F2['REDIS_LOG_TESTS']):
        cases.append(('f2.json', ('unit', 'required'), [name for name in required if name != test]))
    for name, keys, bad in cases:
        doc = read(folder/name)
        parent = doc
        for key in keys[:-1]:
            parent = parent[key]
        check(parent[keys[-1]] != bad, 'negative control unchanged')
        parent[keys[-1]] = bad
        try:
            if name.startswith('processors'):
                LOAD['validate'](doc)
            elif name == 'f2a.json':
                processors(folder, read(folder/'f1.json'), doc, False)
            elif name == 'f2.json':
                workspace(doc, False)
            else:
                recovery(folder, doc, read(folder/'f2.json'), False, 'extended' in name, inputs)
        except (AssertionError, ValueError):
            continue
        raise AssertionError(f'accepted changed {name} field {keys}')
    print('Rejected', len(cases), 'altered reports')


def check_inventory(folder, index):
    check(not folder.is_symlink() and not any(p.is_symlink() for p in folder.rglob('*')),
          'invalid evidence directory')
    files = {p.relative_to(folder).as_posix():sha(p) for p in folder.rglob('*') if
             p.is_file() and p != folder/'index.json'}
    check(files == index['sha256'], 'changed file inventory')
    return files


def comparison_folder(folder, index):
    # The index never supplies a path. Only the immutable, separate comparison
    # trials can be shared. Native gates and timed candidate trials stay local.
    if 'comparison_index_sha256' not in index:
        return folder
    previous = ROOT/'docs/evidence/f3/amd64-stability-20261225'
    path = previous/'index.json'
    expected = '3ab0beb4644c72c6cc6c3150e50492eb494b21a54fd52e97acf01fbeb75a6b77'
    check(not path.is_symlink() and sha(path) == expected == index['comparison_index_sha256'],
          'wrong comparison index')
    prior = read(path)
    check(prior['candidate'] == '86c8014b23c6a724250dd47fe3d8431b5db99bc4' and
          prior['candidate'] != index['candidate'] and 'comparison_index_sha256' not in prior,
          'wrong comparison revision')
    check_inventory(previous, prior)
    return previous


def interrupted_trials(report, parent, inputs):
    """Replay the same reconciliation checks on the separate HTTP crash series."""
    trials = report['trials']
    check(report['schema'] == 'fons.http-interruptions/v1' and len(trials) == 8,
          'HTTP interruption trials')
    end, seen = '', set()
    for row in trials:
        command = row['command']
        check(row['role'] == 'controller' and row['program_commit'] == parent['commit'] and
              row['source'] == inputs['tests/f2/http_restart_linux_test.go'] and
              end < row['started'] < row['ended'] and command['sha256'] not in seen,
              'HTTP interruption inputs')
        end = row['ended']
        seen.add(command['sha256'])
        F3['check_http_restart'](dict(system='linux', mode='standard', commands=[command],
                                      http_restart=row['result']), parent)


def diagnostics(folder, test_rejections, inputs, linux_diagnostics):
    history = comparison_folder(folder, read(folder/'index.json'))
    historical_inputs = inputs if history == folder else sources(read(history/'index.json')['candidate'])[1]
    tools = runpy.run_path(str(ROOT/'tests/f3/review_diagnostics.py'))
    native = read(folder/'linux/f3.json')
    processor = read(folder/'linux/f2a.json')
    old = read(ROOT/'docs/evidence/f3/amd64-20261224/linux/f2a.json')
    projection = sources(tools['PROJECTION'])[1]
    tuning = dict(native, commit=tools['PG_TUNING'])
    pins = read(WEB)['artifacts']
    concurrent = {p: projection[p] for p in tools['CONCURRENT_SOURCES']}
    warmed = sources(tools['DISPLAY'])[1]
    display = {p: warmed[p] for p in tools['CACHE_SOURCES']}
    optimized = sources(tools['FIRST'])[1]
    first = {'internal/workspace/cache.go': optimized['internal/workspace/cache.go']}
    publication = {p: historical_inputs[p] for p in tools['PUBLICATION_SOURCES']}
    web_trials = {k: read(folder/'diagnostics'/f'web-{file}.json')['plan']['source']
                  for k, file in (('shared', 'shared'), ('split', 'split'), ('candidate', 'mixed'))}
    web_apps = (read(folder/'diagnostics/ea8577e-f2.json'), read(folder/'linux/f2.json'))
    web_args = (*web_apps, inputs, smoke, read(ROOT/'tests/f2/budget.json')['smoke'])
    series_args = (*web_apps, inputs, web_args[-1])
    calibration = read(folder/'diagnostics/web-series-calibration.json')
    reports = [
        ('web-series-calibration.json', 'web_series', (*series_args, True), [(('calibration',), False)]),
        ('web-series.json', 'web_series', series_args, [
            (('verdict',), 'incomplete'),
            (('candidate',), '0'*40),
            (('inputs','tests/f2/web_series_test.go'), '0'*64),
            (('binaries','previous'), '0'*64),
            (('runs',0,'build'), 'candidate'),
            (('runs',4,'exit'), 1),
            (('runs',12,'result','batches',96,'latencies_ns',0), 0),
            (('runs',23,'result','matched'), 0),
        ]),
        ('web-preparation.json', 'web_preparation', (web_trials,), [
            (('instrumented',), False),
            (('inputs','old_stmt'), '0'*64),
            (('groups','shared','runs','guard','INSERT INTO counter VALUES(?,?)',3), 0),
            (('groups','split','runs','write1','PRAGMA query_only=ON',2), 0),
            (('groups','candidate','runs','mixed32','COMMIT',2), 0),
        ]),
        ('web-startup.json', 'web_startup', web_apps, [
            (('candidate-1','panic'), True),
            (('candidate-2','ownership_unchanged'), False),
            (('prior-1','exit'), 1),
        ]),
        ('web-mixed.json', 'web_mix', web_args, [
            (('calibration',), True),
            (('plan','binaries','candidate'), '0'*64),
            (('plan','source','internal/workspace/records.go','after'), '0'*64),
            (('plan','client_addition'), ''),
            (('runs',0,'arm'), 'candidate'),
            (('runs',1,'exit'), 1),
            (('runs',3,'batches',0,'elapsed_ns',4), 0),
            (('runs',7,'batches',1,'elapsed_ns'), [1]*192),
            (('runs',12,'additional','runs',1,'errors'), 1),
            (('runs',13,'additional','runs',2,'latencies_ns'), []),
            (('runs',18,'additional','runs',35,'elapsed_ns'), 1),
            (('runs',21,'additional','additional_writes'), 0),
            (('runs',22,'additional','matched'), 3311),
            (('runs',23,'additional','records'), 13311),
        ]),
        ('redis-output.json', 'redis_output', (native, read(history/'diagnostics/redis-output-original.json')), [
            (('commit',), '0'*40),
            (('exit',), 1),
            (('programs', 'HOST'), '0'*64),
            (('programs', 'TOOL'), '0'*64),
            (('programs', 'PREVIOUS'), '0'*64),
            (('driver_sha256',), '0'*64),
            (('test_overlays', 'process_test.go'), '0'*64),
            (('checks', 0, 'facts_stderr_lines'), 2),
            (('checks', 1, 'facts_marker'), True),
            (('checks', 0, 'whole_error_json'), False),
            (('checks', 1, 'reason'), 'other'),
            (('checks', 0, 'cache_stderr_lines'), 1),
            (('checks', 1, 'cache_marker'), True),
            (('checks', 0, 'authoritative_read'), False),
        ]),
        ('linux-media.json', 'media', (native,), [
            (('cases', 0, 'interrupt', 'canary'), None),
            (('cases', 1, 'interrupt', 'canary', 'flushes'), 0),
            (('cases', 2, 'inspect', 'canary'), {}),
            (('cases', -1, 'interrupt', 'canary'), {}),
            (('cases', 0, 'interrupt', 'volatile'), False),
            (('cases', 1, 'inspect', 'published'), True),
            (('cases', -1, 'interrupt', 'refused'), 0),
            (('cases', -1, 'inspect', 'retry'), 2),
            (('cases', -4, 'inspect', 'source'), 1),
            (('cases', -3, 'inspect', 'published'), True),
            (('cases', -2, 'inspect', 'damaged_rejected'), False),
            (('cases', -3, 'inspect', 'staged_receipt'), False),
            (('cases', -1, 'interrupt', 'result'), 'NOT_READY'),
            (('complete',), False),
        ]),
        ('linux-postgres-media.json', 'postgres_media', (read(folder/'diagnostics/linux-media.json'),
                                                         read(folder/'diagnostics/linux-cluster.json')), [
            (('cases', 1, 'interrupt', 'canary', 'writes'), 0),
            (('cases', 2, 'interrupt', 'canary', 'flushes'), 0),
            (('cases', 5, 'interrupt', 'canary'), None),
            (('seed', 'canary'), {}),
            (('cases', 0, 'inspect', 'later'), False),
            (('cases', 1, 'inspect', 'wal'), False),
            (('cases', 2, 'inspect', 'primary'), True),
            (('cases', 3, 'inspect', 'extra'), False),
            (('cases', 4, 'inspect', 'facts'), False),
            (('cases', 4, 'inspect', 'staged_receipt'), False),
            (('cases', 5, 'inspect', 'published'), True),
            (('cases', 6, 'inspect', 'retry'), False),
            (('cases', -1, 'interrupt', 'refused'), 0),
            (('cases', -1, 'interrupt', 'slot'), 'extra'),
            (('cases', -1, 'inspect', 'extra'), False),
            (('cases', -2, 'interrupt', 'result'), 'COMMIT_UNKNOWN'),
            (('cases', -2, 'interrupt', 'reason'), 'workspace.commit'),
            (('cases', -3, 'interrupt', 'boundary'), 'check'),
            (('cases', -3, 'interrupt', 'result'), 'NOT_READY'),
            (('cases', -4, 'interrupt', 'retry'), 'after-change'),
            (('postgres_files', 'initdb'), '0'*64),
        ]),
        ('linux-cluster.json', 'restart', (native['commit'], native['binaries']['full']['sha256'],
                                            read(folder/'diagnostics/linux-media.json')['sha256']['redis']), [
            (('observations', 3, 'result'), 'primary committed'),
            (('observations', -1, 'result'), 'restore not checked'),
            (('observations', 8, 'result'), 'delivery falsely confirmed'),
            (('observations', 10, 'result'), 'pending commit not inspected'),
            (('observations', 15, 'result'), 'lost durable fact'),
            (('observations', 16, 'result'), 'late fact missing'),
            (('observations', 26, 'test'), 'wrong connection'),
            (('observations', 33, 'result'), 'unsafe retry'),
            (('passed', 1), 'omitted'),
        ]),
        ('linux-file-limit.json', 'limits', (native,), [
            (('observations', 'limited_restore', 'reason'), 'request.internal'),
            (('verified_bundle_unchanged',), False),
        ]),
        ('paired-processors.json', 'paired_processors', (old, processor, sha(LOAD['SPEC'])), [
            (('runs', 0, 'effects', 'receipts'), 1),
            (('runs', 1, 'generations'), 1),
        ]),
        ('pair-second.json', 'paired_processors', (old, processor, sha(LOAD['SPEC'])), [
            (('runs', 2, 'cycles', 1, 'accepted'), 1),
        ]),
        ('first-http.json', 'paired_http', (dict(native, commit=tools['INTERIM']), read(WEB)['artifacts']), [
            (('runs', 1, 'effects'), 1),
        ]),
        ('width32-trial.json', 'width_trial', (), [
            (('runs', 4, 'timings', 'held', 'count'), 0),
            (('runs', 6, 'width'), 3),
        ]),
        ('turn-trial.json', 'turn_trial', (), [
            (('runs', 1, 'effects'), 1),
            (('runs', 3, 'phases', 'drain', 'seconds'), 0),
        ]),
        ('cache-pause.json', 'pause', (projection['internal/workspace/cache_linux_test.go'],), [
            (('runs', 0, 'command_us'), 1),
            (('runs', 1, 'exit'), 1),
        ]),
        ('projection-checks.json', 'projection_checks',
         (historical_inputs, sha(history/'diagnostics/210a388-race-failure.json')), [
            (('suites', 'forced', 'cuts'), 0),
            (('suites', 'stress', 'passed', 'TestInterruptedProjection/sqlite'), 0),
            (('suites', 'extra_scripts', 'failed', 'TestFirstProjection/postgres'), 0),
            (('suites', 'forced', 'rebuild_ms', 0), 0),
        ]),
        ('cache-trial.json', 'long_http', (native, pins, tools['PG_TUNING'], concurrent), [
            (('candidate_patch', 'internal/workspace/cache.go'), '0'*64),
            (('runs', 1, 'phases', 'c1', 'timings', 'cache_fill', 'count'), 0),
        ]),
        ('cache-demand.json', 'long_http', (native, pins, tools['PROJECTION'], display), [
            (('runs', 0, 'effects'), 12016),
            (('runs', 1, 'phases', 'c8', 'slowest_p99', 'invoke'), 0),
        ]),
        ('cache-demand-failure.json', 'display_failure',
         (native, display, read(history/'diagnostics/cache-demand.json'),
          sha(history/'diagnostics/cache-demand-failure.json')), [
            (('batch', 'p95_ms'), 1),
            (('report', 'passed'), True),
            (('output',), []),
        ]),
        ('cache-first.json', 'long_http', (native, pins, tools['DISPLAY'], first), [
            (('runs', 0, 'clock', 'duration_ns'), 1),
            (('runs', 0, 'clock', 'stages', 0, 3), 0),
            (('runs', 1, 'clock', 'stages'), []),
            (('runs', 1, 'clock', 'drift_ns'), 2_000_000),
            (('runs', 1, 'clock', 'gaps'), [[1, 2]]),
            (('runs', 2, 'clock', 'throttles'), [[1, 25_000_000, -1, 20]]),
            (('runs', 2, 'phases', 'c32', 'timings', 'publisher', 'count'), 1),
            (('runs', 2, 'phases', 'c8', 'timings', 'skip_first', 'count'), 99999),
        ]),
        ('publication-trial.json', 'long_http', (native, pins, tools['FIRST'], publication), [
            (('runs', 0, 'clock', 'disk', 'totals'), [0, 0, 0, 0]),
            (('runs', 1, 'clock', 'disk', 'busy'), [[1, 100, 0, 0, 0, 0]]),
            (('runs', 2, 'phases', 'c8', 'timings', 'stream_after_receipt', 'count'), 1),
            (('runs', 3, 'phases', 'c32', 'timings', 'through_commit', 'count'), 1),
        ]),
        ('1573e9a-http-repetitions.json', 'long_http', (tuning, pins), [
            (('runs', 2, 'phases', 'c8', 'slowest_p99', 'cache'), 9999),
        ]),
        ('http-repetitions.json', 'long_http', (native, pins), [
            (('repetitions', '32'), 3),
            (('runs', 3, 'load', 50, 'name'), 'wrong'),
        ]),
        ('1573e9a-paired-http.json', 'paired_http', (tuning, pins), [(('runs', 0, 'effects'), 0)]),
        ('1573e9a-paired-http-repeat.json', 'paired_http', (tuning, pins), [(('runs', 0, 'effects'), 0)]),
        ('paired-http-repeat.json', 'paired_http', (native, pins), [(('runs', 0, 'effects'), 0)]),
        ('paired-http.json', 'paired_http', (native, pins), [
            (('runs', 0, 'effects'), 1),
            (('runs', 1, 'phases', 'c32', 'timings', 'sequence', 'count'), 0),
            (('runs', 2, 'load', 1, 'throughput_rps'), 0),
            (('runs', 2, 'phases', 'c8', 'timings', 'publish_wait', 'count'), 1),
            (('runs', 1, 'phases', 'c32', 'tails_ms', 'c32-r2', 'p99', 'http'), 0),
            (('runs', 3, 'phases', 'seed', 'tails_ms', 'seed', 'max', 'commit'), 1e9),
        ]),
    ]
    # Keep every earlier Web run, including outliers. These three revisions
    # had identical programs. The data adapter changed after the third one.
    groups = ('web-series-calibration', 'web-series', 'web-series-2', 'web-series-3')
    ordered = []
    archived = {}
    for revision, digest, batches in (
        ('636c96041d8f781d810a58c77240f6b0dfac5932',
         '3323c95f5318155c3bd690ae679ac251169bafa2087ee8936a36dc1d8b02289b', groups[:2]),
        ('e40f2b5e424a1bc9b4a520ab17962fa525d217ad',
         'e0c420dd8bbb42457d2c18dea28d9a507712c61ef9ee523f5968ee816a9651aa', groups),
        ('c75ee01fee382bb3b61f2b8015d1f2b2e44e7e95',
         'b2b0fdff85171b9e301570fdcbe178fbe6ec20c7b8d833f503fde3e1d02d8d67', groups),
    ):
        label = revision[:7]
        path = folder/'diagnostics'/f'{label}-f2.json'
        earlier = read(path)
        check(sha(path) == digest and earlier['commit'] == revision and
              all(earlier['binaries'] == r['binaries'] for r in archived.values()) and
              all(earlier['binaries'][k] == web_apps[1]['binaries'][k] for k in ('web', 'default')),
              'Web program identity')
        archived[label] = earlier
        for group in batches:
            is_calibration = group == groups[0]
            args = (web_apps[0], earlier, inputs, web_args[-1], is_calibration)
            bad = (('calibration',), False) if is_calibration else (('runs',23,'result','matched'), 0)
            group_name = f'{label}-{group}'
            ordered.append(group_name)
            reports.append((group_name+'.json', 'web_series', args, [bad]))
    initial = archived['636c960']
    tools['interrupted_trials'] = interrupted_trials
    reports.append(('http-interruptions.json', 'interrupted_trials', (initial, inputs), [
        (('trials',0,'source'), '0'*64),
        (('trials',1,'started'), ''),
        (('trials',2,'program_commit'), '0'*40),
        (('trials',7,'result','profiles','postgres','rounds',2,'effects','acknowledged'), '0'),
    ]))
    for group in groups[2:]:
        reports.append((group+'.json', 'web_series', series_args, [
            (('calibration',), True),
            (('runs',0,'result','batches',1,'errors'), 1),
            (('runs',23,'result','receipts'), 1),
        ]))
    previous_end = ''
    samples = set()
    # The client is built with both tags, even though the Web-only server
    # has no data adapter. Match each current run to its own calibration.
    historical_client = 'de7900083b732b4d3297c3342163c62062c540d47ad580af8f87877e9b06fb21'
    for name in (*ordered, *groups):
        trial = read(folder/'diagnostics'/(name+'.json'))
        client = historical_client if name in ordered else calibration['client_sha256']
        check(trial['client_sha256'] == client and
              previous_end < trial['runs'][0]['started'], 'Web series order or client')
        previous_end = trial['runs'][-1]['ended']
        for run in trial['runs']:
            check(run['sha256'] not in samples, 'repeated Web series sample')
            samples.add(run['sha256'])
    previous_trial = 'web-mixed.json'
    for name in ('web-mixed-2.json', 'web-mixed-3.json'):
        earlier = read(folder/'diagnostics'/previous_trial)
        reports.append((name, 'web_mix', (*web_args, earlier), [
            (('runs',0,'started'), earlier['runs'][-1]['ended']),
            (('runs',1,'client_sha256'), read(folder/'diagnostics'/name)['runs'][0]['client_sha256']),
            (('runs',3,'additional_sha256'), '0'*64),
            (('runs',13,'batches',1,'elapsed_ns'), []),
        ]))
        previous_trial = name
    tools['standalone'] = standalone
    previous = read(ROOT/'docs/evidence/f3/amd64-20261224/linux/f2.json')
    intermediate = read(history/'diagnostics/7bfc51f-f2.json')
    before = tools['BEFORE_KEEPER']
    prior_inputs = sources(before)[1]
    check(intermediate['verdict'] == 'passed' and intermediate['commit'] == before and
          intermediate['budget_sha256'] == sha(ROOT/'tests/f2/budget.json'), 'intermediate F2 inputs')
    series = dict(native, commit=before)
    client = (previous, intermediate, prior_inputs, smoke)
    reports.extend([
        ('7bfc51f-paired-http.json', 'paired_http', (series, pins), [(('runs', 1, 'effects'), 0)]),
        ('7bfc51f-paired-http-repeat.json', 'paired_http', (series, pins), [(('runs', 0, 'effects'), 0)]),
        ('7bfc51f-http-repetitions.json', 'long_http', (series, pins), [
            (('runs', 2, 'phases', 'c8', 'slowest_p99', 'verify'), 9999),
        ]),
        ('keeper-trial.json', 'keeper_trial', (native, prior_inputs, historical_inputs), [
            (('hashes', 'candidate'), '0'*64),
            (('stage_overlay', 'observer', 1), 'changed'),
            (('runs', 1, 'phases', 'c8', 'slowest_p99', 'keeper_io'), 9999),
            (('runs', 3, 'phases', 'seed', 'timings', 'keeper_wait', 'count'), 1),
            (('runs', 5, 'effects'), 0),
            (('runs', 7, 'clock', 'stages'), []),
        ]),
        ('standalone-client-check.json', 'client_trial', (*client, 2), [
            (('runs', 0, 'profiles', 'web', 'committed'), 1),
        ]),
        ('standalone-tail.json', 'client_trial', client, [
            (('binaries', 'previous', 'data'), '0'*64),
            (('overlay', 0, 1), 'changed'),
            (('runs', 3, 'bracket_ns'), 1000000),
            (('runs', 6, 'batches', 'postgres-local', 7, 'p99', 4), -1),
            (('runs', 7, 'batches', 'web', 11, 'count'), 191),
            (('runs', 14, 'batches', 'postgres-local', 7, 'slow'), []),
        ]),
        ('web-writer-trial.json', 'client_trial', (*client, 24, True), [
            (('patch_sha256',), '0'*64),
            (('runs', 3, 'batches', 'web', 1, 'peak', 2), -1),
            (('runs', 8, 'batches', 'web', 5, 'busy'), [[0, 1, 1, 1, 1, 1]]),
        ]),
    ])
    reports.append(('standalone.json', 'standalone', (
        previous, read(history/'diagnostics/210a388-f2.json'), intermediate), [
            (('binaries', 'candidate', 'data'), '0' * 64),
            (('runs', 2, 'build'), 'previous'),
            (('runs', 0, 'profiles', 'postgres-local', 'measured', 5, 'ops_per_second'), 1),
            (('runs', -1, 'profiles', 'sqlite-web', 'execution', 'event_effects'), '0'),
            (('runs', -1, 'profiles', 'web', 'remaining_workers'), 1),
    ]))
    if linux_diagnostics:
        cross = runpy.run_path(str(ROOT/'tests/f3/windows_build.py'))
        reference = cross['reference'](history/'diagnostics/native-1478e69/windows', tools['INTERIM'])
        previous = read(history/'diagnostics/1573e9a-windows-cross.json')
        check(previous['commit'] == tools['PG_TUNING'] and previous['reference'] == tools['INTERIM']
              and previous['native_tests'] is False and len(previous['test_builds']) == 24,
              'previous cross-build coverage')
        tools['cross'] = cross['validate']
        reports.append(('windows-cross.json', 'cross',
                        (native['commit'], tools['INTERIM'], reference, previous['test_builds']), [
            (('commit',), tools['INTERIM']),
            (('native_tests',), True),
            (('binaries', 'default', 'sha256'), '0' * 64),
            (('binaries', 'full', 'tags'), ''),
            (('binaries', 'web', 'packages_sha256'), '0' * 64),
            (('test_builds', 'fons.dev/fons/tests/f3', 'machine'), 0),
            (('test_builds',), {}),
            (('web_writer', 'tests'), {}),
            (('web_writer', 'tags'), 'fons_web,fons_data'),
        ]))
        tools['pending_windows'](read(folder/'diagnostics/windows-unstarted.json'), native['commit'])
    # Keep the allowlist explicit. New diagnostics always use the current
    # folder, even if a report happens to exist under the same name elsewhere.
    historical = {
        'first-http.json', 'width32-trial.json', 'turn-trial.json', 'keeper-trial.json',
        'projection-checks.json', 'cache-trial.json', 'cache-demand.json',
        'cache-demand-failure.json', 'cache-first.json',
        'cache-pause.json', 'publication-trial.json', 'standalone.json',
        'standalone-client-check.json', 'standalone-tail.json', 'web-writer-trial.json',
        *(version + '-' + name for version in ('1573e9a', '7bfc51f') for name in
          ('paired-http.json', 'paired-http-repeat.json', 'http-repetitions.json')),
    }
    rejected = 0
    for filename, name, args, mutations in reports:
        base = history if filename in historical else folder
        path = base/'diagnostics'/filename
        tools[name](read(path), *args)
        if not test_rejections:
            continue
        for keys, bad in mutations:
            doc = read(path)
            parent = doc
            for k in keys[:-1]:
                parent = parent[k]
            check(parent[keys[-1]] != bad, 'unchanged diagnostic control')
            parent[keys[-1]] = bad
            try:
                tools[name](doc, *args)
            except ValueError:
                rejected += 1
                continue
            raise AssertionError(f'accepted altered {filename} {keys}')
    if test_rejections:
        print('Rejected', rejected, 'altered diagnostics')


def windows_runs(doc, index):
    """Check archived CI metadata without trusting any URL as an input."""
    target = index['targets']['windows']
    check(index['verdict'] == 'passed' and doc['commit'] == index['candidate']
          and len(doc['runs']) == 2, 'Windows application runs')
    seen = set()
    for run, suite, key, artifacts in zip(doc['runs'], ('processors', 'workspace'),
            ('processor_run', 'workspace_run'), (['f2a-windows-amd64-native-evidence'],
            ['f2-workspace-windows-amd64', 'f3-workspace-windows-amd64']), strict=True):
        rid = run['id']
        check(run['suite'] == suite and run['platform'] == 'windows/amd64' and run['conclusion'] == 'success'
              and rid == target[key] and rid > 0 and rid not in seen and run['job'] > 0 and run['steps'] > 0
              and run['url'] == f'https://github.com/molicherry/Fons/actions/runs/{rid}'
              and sorted(a['name'] for a in run['artifacts']) == artifacts, 'Windows job ' + suite)
        seen.add(rid)
        for item in run['artifacts']:
            check(item['id'] > 0 and item['size_in_bytes'] > 0 and
                  re.fullmatch('sha256:[a-f0-9]{64}', item['digest']), 'Windows artifact metadata')


def application_diagnostics(folder, index, test_rejections, linux_diagnostics):
    """Reuse the complete platform review and add only the independent evidence."""
    import sys
    sys.path.insert(0, str(ROOT/'tests/f3'))
    import review_notebook as app
    import repeat_notebook as repeat
    import notebook_phases as phases
    import review_diagnostics as tools
    import summarize_writes as series
    import compare_data as data
    import windows_build as cross

    prior = ROOT/'docs/evidence/f3/amd64-recovery-20261226'
    check(sha(prior/'index.json') == index['history_index_sha256'] ==
          'd2009b49255965ae54b370e265b5234561c47209c5012832489f0fb95347324e', 'wrong investigation')
    check_inventory(prior, read(prior/'index.json'))
    previous_app = data.parent("application").parents[1]
    check(sha(previous_app/'index.json') == 'e44f1329bfacac92a0f8f1635beda4529ab40b9b15f487da4d66997f15ce6c43',
          'application comparison baseline')
    check_inventory(previous_app, read(previous_app/'index.json'))
    attached = data.parent('attached').parents[1]
    check(sha(attached/'index.json') == '2af206d4959df62cd8454a6ce8cc689b03ebce2356784bca72c50d1d2ba9103e',
          'attached comparison baseline')
    check_inventory(attached, read(attached/'index.json'))
    check(sha(folder/'notices-index.json') == sha(ROOT/'docs/third-party.json'), 'notice inventory')
    head = index['candidate']
    linux, records = folder/'linux', folder/'diagnostics'
    combined = read(records/'linux-combined-race.json')
    required = {'fons.dev/fons/sdk/host/' + name for name in F3['SDK_CASES']}
    required.add('fons.dev/fons/tests/f4/api/TestAPIVisibility')
    check(required <= set(combined['passed']), 'missing Linux SDK checks')
    r = read(linux/'application.json')
    app.review(r, head)
    app.native(r, linux)
    checksum = sha(linux/'application.json')
    repeats = read(records/'application-repeats.json')
    repeat.validate(repeats, r, checksum)
    trace = read(records/'application-phases.json')
    phases.validate(trace, r, repeats)
    web = [records/'web-calibration.json', *sorted(records.glob('web-series-*.json'))]
    check(len(web) >= 3, 'paired measurements missing')
    http = [records/'http.json', records/'http-inverted.json']
    writes = series.analyze(linux, web, http)
    check(writes['web_previous'] == data.ATTACHED and read(records/'writes.json') == writes, 'paired summaries')
    comparisons = {k: read(records/f'full-http-{k}.json') for k in data.BASELINES}
    for name, report in comparisons.items():
        data.validate(report, name, linux/'f2.json', smoke)
    check(len({rpt['client_sha256'] for rpt in comparisons.values()}) == 1, 'different smoke clients')
    reads = read(records/'web-reads.json')
    data.validate(reads, 'attached', linux/'f2.json', smoke, reads=True)
    reference = ROOT/'docs/evidence/f3/amd64-stability-20261225/diagnostics/native-1478e69/windows'
    packages = set(read(prior/'diagnostics/windows-cross.json')['test_builds']) | {
        'fons.dev/fons/sdk/host', 'fons.dev/fons/tests/f4/api'}
    windows_cross = read(records/'windows-cross.json')
    cross.validate(windows_cross, head, tools.INTERIM,
                   cross.reference(reference, tools.INTERIM), packages)
    if linux_diagnostics:
        if (records/'windows-unstarted.json').is_file():
            tools.pending_windows(read(records/'windows-unstarted.json'), head)
    else:
        # index.json is not part of its own checksum list. Reconstruct its
        # application references from the verified reports and pinned parents.
        def check_references(doc):
            check(doc == dict(
                attached_reference=data.ATTACHED, attached_index_sha256=sha(attached/'index.json'),
                application_reference=data.BASELINES['application'][0],
                previous_application_index_sha256=sha(previous_app/'index.json'),
                api_sha256=sha(F3['API_LOCK']), reference=data.RECOVERY, cases=sorted(r['cases']),
                consumer='linux/application.json',
                native_parents=['linux/'+k+'.json' for k in ('f1', 'f2a', 'processors', 'f2', 'f3')],
                linked_A_cases=sorted({a for case in r['cases'].values() for a in case['reuse']}),
                observer_sources=sorted(p.name for p in records.glob('*.txt')),
                reports=sorted(p.name for p in records.glob('*.json'))), 'changed application index')

        check_references(index['additional'])
        check(read(records/'consumer-reuse.json') == app.joined(r, folder), 'changed A case references')
        runs = read(records/'windows-runs.json')
        windows_runs(runs, index)
        win = folder/'windows'
        probe = runpy.run_path(str(ROOT/'tests/f2a/volumes.py'))
        pressure = read(win/'processors.json')
        volumes = read(win/'volumes.json')
        check(pressure.get('data_volume') == LOAD['RUNNER_VOLUME'] and
              pressure['finished_at'] <= volumes['started'], 'Windows processor data volume')
        windows_parent = read(win/'f2a.json')
        probe['validate'](volumes, head, sha(win/'f2a.json'), windows_parent)
        workspace_report = read(win/'f3.json')
        app_smoke = workspace_report['application_smoke']
        passed(app_smoke['assembly'], F3['SDK_CASES'])
        tests = sorted(r['tests']['race'])
        passed(app_smoke['notebook'], tests)
        commands = [cmd for cmd in workspace_report['commands'] if cmd['name'] == 'notebook']
        check(len(commands) == 1 and commands[0]['cwd'] == 'consumer' and commands[0]['exit_code'] == 0
              and commands[0]['argv'][1:] == ['test', '-mod=readonly', '-tags=fons_web', '-json', '-count=1',
                                               '-run', '^('+'|'.join(tests)+')$', '.'], 'Windows consumer command')

        def check_export(export):
            latest = r['builds'][app.LATEST]
            check(dict(export, profiles=latest['profiles']) == latest, 'different Windows consumer or SDK')
            app.inspect_builds({**r['builds'], app.LATEST: export}, head)
            for name, profile in export['profiles'].items():
                source = latest['profiles'][name]
                pe = windows_cross['notebook'][name]['binary']
                check(profile['sha256'] != source['sha256'] and
                      all(profile[k] == source[k] for k in ('sources', 'imports')) and
                      all(profile[k] == pe[k] for k in ('sha256', 'bytes')), 'native application inputs')

        check_export(workspace_report['application_export'])
    if test_rejections:
        from copy import deepcopy
        cases = [
            (('cases','E01','reuse'), []),
            (('builds','21','startup'), 'reopened'),
            (('builds','31','startup'), 'reopened'),
            (('builds','32','app'), app.SECOND),
            (('builds','41','startup'), 'reopened'),
            (('builds','3p','profiles','headless','sha256'), r['builds']['32']['profiles']['headless']['sha256']),
            (('builds',app.LATEST,'profiles','web','linked'), {}),
            (('builds','12','sdk','commit'), app.PREVIOUS),
            (('builds','22','locks','go.sum'), '0'*64),
            (('builds','22','profiles','headless','linked'), {}),
            (('samples',0,'rows'), 0),
            (('workload','final','rows'), 5903),
            (('tests','pressure','rejected'), 0),
            (('tests','race','TestIndependentIngress'), 0),
            (('upgrade','rejected','jump'), 'reopened'),
            (('upgrade','upgrades',0,'atomic_selection_cut'), False),
            (('upgrade','upgrades',1,'old_binary_refused'), False),
            (('upgrade','upgrades',1,'migration'), '0'*64),
            (('upgrade','upgrades',1,'lookup','keys'), ['item', 'revision', 'body']),
            (('upgrade','rejected','same_revision'), 'reopened'),
            (('upgrade','rejected','skip_third'), 'reopened'),
            (('upgrade','upgrades',2,'migration'), '0'*64),
            (('upgrade','upgrades',2,'old_usable_after_cut'), False),
            (('upgrade','replay_after_trim'), 1),
            (('upgrade','rollbacks',0,'program'), r['upgrade']['before_pin']),
            (('upgrade','rollbacks',1,'preserved_copy_sha256'),
             r['upgrade']['rollbacks'][0]['preserved_copy_sha256']),
            (('peers','confirmed_replay'), False),
            (('presentation','clients',1,'revoked_status'), 200),
            (('presentation','denied_peer_sessions'), 0),
            (('idle',1,'sockets'), 1),
            (('idle',0,'goroutines_at_eof'), 3),
            (('idle',3,'samples',5,'sockets'), 1),
            (('default','packages'), 152),
        ]
        # A complete earlier pin and its matching locks must still fail
        # when the measured export has changed.
        if app.second_preview(head) != app.SECOND:
            earlier = read(previous_app/'linux/application.json')
            stale = deepcopy(r['builds'])
            for key in ('12', '22', '32', app.LATEST):
                old = earlier['builds']['32' if key == app.LATEST else key]
                check(old['sdk']['commit'] == app.SECOND, 'wrong prior SDK')
                for field in ('sdk', 'sdk_checksums', 'locks'):
                    stale[key][field] = old[field]
            cases.append((('builds',), stale))

        # Change all references to the same SDK. Comparing them with
        # one another alone would miss the substituted export.
        for field in ('archive', 'module', 'go.mod'):
            builds = deepcopy(r['builds'])
            for key in ('12', '22', '32', app.LATEST):
                pair = builds[key]
                if field == 'archive':
                    pair['sdk']['zip_sha256'] = '0'*64
                    continue
                sums = pair['sdk_checksums']
                n = int(field == 'go.mod')
                sums[n] = sums[n].rsplit(' ', 1)[0] + ' ' + sums[1-n].rsplit(' ', 1)[1]
                raw = app.git('show', pair['app'] + ':examples/notebook/go.sum')
                pair['locks']['go.sum'] = app.sha(("\n".join(sums)+"\n").encode() + raw)
            cases.append((('builds',), builds))

        def reject(original, validator, changes):
            for path, bad in changes:
                value = target = deepcopy(original)
                for key in path[:-1]:
                    target = target[key]
                check(target[path[-1]] != bad, 'unchanged control')
                target[path[-1]] = bad
                try:
                    validator(value)
                except (AssertionError, ValueError):
                    continue
                raise AssertionError('accepted altered field ' + str(path))
            return len(changes)

        total = reject(r, lambda doc: app.review(doc, head), cases)
        for baseline, report in comparisons.items():
            total += reject(report, lambda doc: data.validate(doc, baseline, linux/'f2.json', smoke), [
                (('binaries','previous'), '0'*64),
                (('runs',4,'iteration'), 0),
                (('runs',5,'started'), report['started']),
                (('runs',7,'result','execution','event_effects'), '0'),
                (('runs',8,'result','measured',5,'count'), 191),
                (('summary','sqlite-web','32','candidate','rates','samples'), 71),
            ])
        total += reject(reads, lambda doc: data.validate(doc, 'attached', linux/'f2.json', smoke, reads=True), [
            (('client_sha256',), '0'*64),
            (('runs', 2, 'iteration'), 0),
            (('runs', 4, 'additional', 'matched'), 0),
            (('runs', 7, 'additional', 'runs', 1, 'latencies_ns', 0), 0),
            (('summary', 'mixed', '32', 'candidate', 'requests'), 1),
        ])
        total += reject(repeats, lambda doc: repeat.validate(doc, r, checksum), [
            (('runs',1,'pair'), '21'),
            (('runs',2,'samples',3,'latencies_ns',190), 0),
            (('runs',3,'verified','receipts'), 1871),
            (('comparisons',app.LATEST,'batch','rates','samples'), 71),
        ])
        total += reject(trace, lambda doc: phases.validate(doc, r, repeats), [
            (('pair',), '22'),
            (('builds','native','test_sha256'), '0'*64),
            (('builds','timed','sources','sdk/host/host.go','overlay'), '0'*64),
            (('runs',1,'phase_ns',0,0,4), 0),
            (('runs',1,'observation','burst','ns','peer_commit',2), -1),
        ])
        if not linux_diagnostics:
            total += reject(workspace_report['application_export'], check_export, [
                (('locks','go.mod'), '0'*64),
                (('sdk','zip_sha256'), '0'*64),
                (('profiles','headless','sha256'), r['builds'][app.LATEST]['profiles']['headless']['sha256']),
                (('profiles','web','imports'), []),
            ])
            total += reject(index['additional'], check_references, [
                (('api_sha256',), '0'*64),
                (('attached_reference',), data.RECOVERY),
                (('linked_A_cases',), []),
                (('reports',), []),
            ])
            total += reject(runs, lambda doc: windows_runs(doc, index), [
                (('runs',1,'conclusion'), 'failure'),
                (('runs',0,'id'), runs['runs'][1]['id']),
                (('runs',0,'artifacts',0,'digest'), ''),
            ])
            total += reject(volumes, lambda doc: probe['validate'](
                doc, head, sha(win/'f2a.json'), windows_parent), [
                (('volumes','other','system'), True),
                (('runs',0,'f2a','data_volume','runner'), True),
                (('runs',1,'f2a','runs','single','passed'), not volumes['runs'][1]['f2a']['runs']['single']['passed']),
                (('runs',2,'f2a','runs','pipeline','receipts'), 0),
                (('runs',1,'reopened','receipts'), 2016),
                (('runs',3,'write_and_sync_ns'), [1]),
                (('runs',5,'groups',0,'passed'), not volumes['runs'][5]['groups'][0]['passed']),
                (('runs',7,'groups',1,'pipe_ms','connect','p99_ms'), 0),
            ])
        print('Rejected', total, 'altered application and comparison reports')


def review_scope(index, linux_diagnostics):
    if linux_diagnostics:
        check(index['schema'] == 'fons.f3-linux-diagnostics/v1' and
              index.get('verdict') == 'incomplete' and index.get('pending') == ['windows/amd64'] and
              set(index['targets']) == {'linux'}, 'expected incomplete Linux diagnostics')
        return ('linux',)
    check(index['schema'] == 'fons.f3-evidence/v1' and not index.get('pending') and
          set(index['targets']) == {'linux', 'windows'}, 'both native platforms required')
    return ('linux', 'windows')


def review(folder, test_rejections=False, linux_diagnostics=False):
    index = read(folder/'index.json')
    systems = review_scope(index, linux_diagnostics)
    check(not linux_diagnostics or not (folder/'windows').exists(), 'unexpected candidate Windows reports')
    files = check_inventory(folder, index)
    commit = index['candidate']
    original, inputs = sources(commit)
    check(read(folder/'sources.json') == inputs == F2['source_index']() and
          read(folder/'processor-sources.json') == LOAD['F2A']['source_index'](),
          'use the measured code revision for review')
    pins = [platform(folder/system, commit, original, inputs) for system in systems]
    if not linux_diagnostics:
        check(pins[0] == pins[1], 'guest pins differ')
    if 'tests/f3/notebook.py' in inputs:
        application_diagnostics(folder, index, test_rejections, linux_diagnostics)
    else:
        diagnostics(folder, test_rejections, inputs, linux_diagnostics)
    if test_rejections:
        negative_checks(folder/'linux', inputs)
        try:
            review_scope(index, not linux_diagnostics)
        except ValueError:
            print('Rejected the wrong evidence scope')
        else:
            raise AssertionError('mixed native and diagnostic evidence')
    status = ('on linux/amd64 only. INCOMPLETE. Windows amd64 native results missing.'
              if linux_diagnostics else 'on linux/amd64 and windows/amd64')
    print('Rechecked', len(files), 'files for', commit, status)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('folder', type=Path, help='F3 evidence directory with index.json')
    parser.add_argument('--test-rejections', action='store_true', help='also reject altered copies in memory')
    parser.add_argument('--linux-diagnostics', action='store_true',
                        help='check a separate incomplete Linux index. Cannot certify both platforms.')
    args = parser.parse_args()
    review(args.folder.resolve(), args.test_rejections, args.linux_diagnostics)
