"""Native A12 processor and headless checks using a successful F2a run."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing, ExitStack
import json
import math
import os
from pathlib import Path
import platform
import runpy
import secrets
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from threading import Barrier
import time

ROOT = Path(__file__).resolve().parents[2]
F2A = runpy.run_path(str(ROOT / 'scripts/verify-f2a.py'))
native, digest, now = (F2A[k] for k in ('native', 'digest', 'timestamp'))
check = native.check
SPEC = Path(__file__).with_name('processors.json').resolve()
BUDGET = json.loads(SPEC.read_bytes())
LOAD, LIFE = BUDGET['load'], BUDGET['lifecycle']
CHAIN = json.loads((ROOT / 'tests/f2a/budgets.json').read_bytes())['chains']
F1 = json.loads((ROOT / 'tests/f1/budgets.json').read_bytes())
# Python 3.12 on Windows uses GetTickCount64 for monotonic(). Its tick
# can exceed the entire request. perf_counter uses QueryPerformanceCounter.
CLOCK = time.perf_counter
WINDOWS = sys.platform == 'win32'
RUNNER_VOLUME = native.RUNNER_VOLUME
PAYLOAD = 'a' * LOAD['payload_bytes']
OVERSIZED = {'65536': 'example.input', '1048576': 'cli.input-size'}


def seed(app):
    # Only a disposable, stopped installation gets synthetic baseline rows.
    with closing(sqlite3.connect(app.db)) as db, db:
        db.execute('PRAGMA foreign_keys=ON')
        db.executemany("""INSERT INTO example_transform_records
            (app_id,record_id,text,revision,last_operation_id) VALUES('test-app',?,?,1,?)""",
            ((f'seed-{i}', 'X' * LOAD['seed_text_bytes'], f'seed-{i}') for i in range(LOAD['initial_records'])))


def check_effects(db, expected, seeds):
    # Count-only joins can match the same receipt twice. Match against the
    # driver's in-memory intent, never against an ID inferred from the DB.
    records = expected.copy()
    pending = {op: key for key, op in expected.items()}
    check(len(pending) == len(records), 'reused operation')
    initial = {f'seed-{i}' for i in range(seeds)}
    for app, key, text, revision, op in db.execute(
            'SELECT app_id,record_id,text,revision,last_operation_id FROM example_transform_records'):
        check(app == 'test-app' and revision == 1, 'record scope or revision')
        if key in initial:
            initial.remove(key)
            check(op == key and text == 'X' * LOAD['seed_text_bytes'], 'changed seed')
        else:
            check(key in records and records.pop(key) == op and text == PAYLOAD.upper(), 'record identity')
    check(not records and not initial, 'missing record')
    command, version = (native.COMMAND[k] for k in ('command_id', 'contract_version'))
    for app, cmd, scope, op, ver, target, outcome, contract, result in db.execute(
            """SELECT app_id,command_id,idempotency_scope,operation_id,contract_version,
               target_scope_json,outcome,result_contract,result_json FROM fons_command_receipts"""):
        check(app == 'test-app' and cmd == command and scope == 'deployment:local' and
              op in pending and ver == version and outcome == 'succeeded' and
              contract == command + '@' + version, 'receipt identity')
        key = pending.pop(op)
        check(json.loads(target) == dict(record_id=key) and
              json.loads(result) == dict(record_id=key, revision='1', text=PAYLOAD.upper()), 'stored effect')
    check(not pending, 'missing receipt')
    return dict(records=seeds + len(expected), receipts=len(expected), matching=len(expected),
                checked_seeds=seeds, checked_intents=len(expected))


def effects(app, expected):
    with closing(sqlite3.connect(app.db.as_uri() + '?mode=ro', uri=True)) as db:
        db.execute('BEGIN')
        return check_effects(db, expected, LOAD['initial_records'])


def receipt_controls():
    # Exercise the verifier without changing the measured Host or database.
    cases = {
        'orphan': "UPDATE example_transform_records SET last_operation_id='A' WHERE record_id='b'",
        'swap': """UPDATE example_transform_records
                   SET last_operation_id=CASE record_id WHEN 'a' THEN 'B' ELSE 'A' END
                   WHERE record_id IN ('a','b')""",
        'scope': "UPDATE fons_command_receipts SET idempotency_scope='wrong'",
        'target': "UPDATE fons_command_receipts SET target_scope_json='{}'",
        'result': "UPDATE fons_command_receipts SET result_json='{}'",
        'seed': "UPDATE example_transform_records SET text='changed' WHERE record_id='seed-0'",
        'missing': "DELETE FROM fons_command_receipts WHERE operation_id='B'",
        'extra': "INSERT INTO fons_command_receipts SELECT * FROM fons_command_receipts LIMIT 1",
    }
    with closing(sqlite3.connect(':memory:')) as db:
        db.executescript("""
            CREATE TABLE example_transform_records(app_id,record_id,text,revision,last_operation_id);
            CREATE TABLE fons_command_receipts(app_id,command_id,idempotency_scope,operation_id,
                contract_version,target_scope_json,outcome,result_contract,result_json);
        """)
        expected = {'a': 'A', 'b': 'B'}
        db.execute("INSERT INTO example_transform_records VALUES('test-app','seed-0',?,1,'seed-0')",
                   ('X' * LOAD['seed_text_bytes'],))
        for key, op in expected.items():
            db.execute("INSERT INTO example_transform_records VALUES('test-app',?,?,1,?)",
                       (key, PAYLOAD.upper(), op))
            db.execute("""INSERT INTO fons_command_receipts VALUES('test-app','example.transform.put',
                          'deployment:local',?,'1.0.0',?,'succeeded','example.transform.put@1.0.0',?)""",
                       (op, json.dumps(dict(record_id=key)),
                        json.dumps(dict(record_id=key, revision='1', text=PAYLOAD.upper()))))
        check_effects(db, expected, 1)
        for name, sql in cases.items():
            db.execute('SAVEPOINT sample')
            db.execute(sql)
            try:
                check_effects(db, expected, 1)
            except AssertionError:
                pass
            else:
                raise AssertionError('accepted inconsistent control: ' + name)
            finally:
                db.execute('ROLLBACK TO sample')
                db.execute('RELEASE sample')
        check_effects(db, expected, 1)
    return sorted(cases)


def check_rejected(app, rejected):
    if not rejected:
        return
    # Prove that no rejected intent left either half of a commit before retry.
    where = '(' + ','.join('?' for _ in rejected) + ')'
    with closing(sqlite3.connect(app.db.as_uri() + '?mode=ro', uri=True)) as db:
        for sql, keys in [
            ('SELECT count(*) FROM fons_command_receipts WHERE operation_id IN ', [op for op, _ in rejected]),
            ('SELECT count(*) FROM example_transform_records WHERE record_id IN ', [key for _, key in rejected])
        ]:
            check(db.execute(sql + where, keys).fetchone() == (0,), 'rejected request had effects')


def oversized(app):
    errors = {}
    for size in LOAD['rejected_bytes']:
        key = 'oversized-' + str(size)
        op = app.window() + secrets.token_hex(16)
        error = app.call('command', 'invoke', '--command', native.COMMAND['command_id'],
                         '--contract-version', native.COMMAND['contract_version'], '--operation-id', op,
                         '--input', '-', payload=dict(record_id=key, text='b' * size, expected_revision='0'),
                         error='INVALID_ARGUMENT')
        check_rejected(app, [(op, key)])
        check(error['reason'] == OVERSIZED[str(size)], 'unexpected rejection reason')
        errors[str(size)] = error['reason']
    return errors


def percentiles(values):
    if not values:
        return {}
    ordered = sorted(values)
    return {f'p{p}_ms': ordered[math.ceil(p * len(values) / 100) - 1] for p in (50, 95, 99, 100)}


def save(app, op, key):
    value = app.put(op, key, PAYLOAD, deadline=F1['limits']['command_deadline_ms'] / 1000)
    check(value == dict(record_id=key, revision='1', text=PAYLOAD.upper()), 'retry result')


def host_cpu(app):
    """Cumulative user and kernel milliseconds, outside the barrier timer."""
    if WINDOWS:
        c = native.winclient.counters(app.process.pid)
        return c['host_user'] / 10000, c['host_kernel'] / 10000
    # /proc/pid/stat fields 14 and 15 follow the parenthesized process name.
    fields = (Path('/proc')/str(app.process.pid)/'stat').read_text().rsplit(') ', 1)[1].split()
    scale = 1000 / os.sysconf('SC_CLK_TCK')
    return int(fields[11]) * scale, int(fields[12]) * scale


def timing_details(before, after, release, completed):
    index = max(range(len(completed)), key=lambda i: max(completed[i])-release[i])
    arrivals = sorted((t-release[index])*1000 for t in completed[index])
    return dict(user_ms=after[0]-before[0], kernel_ms=after[1]-before[1],
                slowest_wave=index+1, reply_offsets_ms=arrivals)


def burst(app, prefix, clients, count, expected, *, sampler=None):
    check(count % clients == 0, 'partial wave')
    window = app.window()
    accepted, rejected, intents = [], [], []
    reasons = Counter()
    deadline = F1['limits']['command_deadline_ms'] / 1000
    limit = LOAD['burst'] if clients == LOAD['burst']['concurrency'] else LOAD
    release, wave_accepted = [], []

    def invoke(i):
        key = f'{prefix}-{i}'
        op = window + secrets.token_hex(16)
        params = dict(native.COMMAND, operation_id=op,
                      input=dict(record_id=key, expected_revision='0', text=PAYLOAD))
        barrier.wait()
        began = CLOCK()
        reply = app.rpc('command.invoke', params, deadline=deadline)
        end = CLOCK()
        ms = (end - began) * 1000
        reason = None
        if reply['ok']:
            result = reply['result']
            check(result['operation_id'] == op and result['outcome'] == 'succeeded' and
                  result['value'] == dict(record_id=key, revision='1', text=PAYLOAD.upper()),
                  'wrong application result')
        else:
            error = reply['error']
            reason = error['reason']
            check(clients == LOAD['burst']['concurrency'] and reply['result'] is None and
                  error['code'] == 'RESOURCE_EXHAUSTED' and reason in LOAD['burst']['allowed_reasons'],
                  'unexpected response ' + error['code'] + '/' + reason)
        return end, ms, reason, op, key

    # A barrier per wave gives all clients a worker before the stopwatch
    # starts. The elapsed time includes gaps between waves and excludes retry.
    barrier = Barrier(clients, action=lambda: release.append(CLOCK()), timeout=10)
    completed, issued = [], []
    waves = []
    before = host_cpu(app)
    with ThreadPoolExecutor(max_workers=clients) as pool:
        for first in range(0, count, clients):
            if sampler is not None:
                initial = sampler.before(app.process.pid)
                if not waves:
                    origin = initial[0]
            rows = list(pool.map(invoke, range(first, first + clients)))
            if sampler is not None:
                waves.append(sampler.after(app.process.pid, initial, release[-1], rows, origin))
            wave_accepted.append(sum(r[2] is None for r in rows))
            check(wave_accepted[-1] >= LOAD['burst']['minimum_accepted_per_wave'],
                  'wave made no progress')
            completed.append([r[0] for r in rows])
            for _, ms, reason, op, key in rows:
                issued.append((key, op))
                if reason is None:
                    accepted.append(ms)
                else:
                    rejected.append(ms)
                    reasons[reason] += 1
                    intents.append((op, key))
    after = host_cpu(app)
    elapsed = max(completed[-1]) - release[0]
    check_rejected(app, intents)
    retries = []
    for op, key in intents:
        began = CLOCK()
        save(app, op, key)
        retries.append((CLOCK() - began) * 1000)
    for key, op in issued:
        check(key not in expected, 'repeated record')
        expected[key] = op
    timings = percentiles(accepted)
    denied = percentiles(rejected)
    rate = len(accepted) / elapsed
    ok = (elapsed <= LOAD['maximum_seconds'] and rate >= LOAD['throughput_accepted_per_second'] and
          timings['p95_ms'] <= limit['p95_ms'] and timings['p99_ms'] <= limit['p99_ms'] and
          (not denied or denied['p95_ms'] <= limit['p95_ms'] and denied['p99_ms'] <= limit['p99_ms']))
    timing = timing_details(before, after, release, completed)
    if sampler is not None:
        timing['waves'] = waves
    return dict(name=prefix, clients=clients, requests=count, seconds=elapsed, accepted=len(accepted),
                timing=timing,
                accepted_per_second=rate, wave_accepted=wave_accepted, success_ms=timings,
                denied_ms=denied, rejected=len(rejected),
                reasons=dict(reasons), retried=len(retries), retry_ms=percentiles(retries), errors=0, passed=ok)


def process_sample(app, start):
    pid = app.process.pid
    if WINDOWS:
        import ctypes as ct
        from ctypes import wintypes as w
        from winclient import api, kernel, Memory, require
        query = api(kernel, 'K32GetProcessMemoryInfo', w.BOOL, w.HANDLE, ct.POINTER(Memory), w.DWORD)
        handles = api(kernel, 'GetProcessHandleCount', w.BOOL, w.HANDLE, w.LPDWORD)
        access = api(kernel, 'OpenProcess', w.HANDLE, w.DWORD, w.BOOL, w.DWORD)
        proc = access(0x410, False, pid)
        require(proc)
        try:
            mem, n = Memory(ct.sizeof(Memory)), w.DWORD()
            require(query(proc, ct.byref(mem), mem.cb))
            require(handles(proc, ct.byref(n)))
            # PROCESS_MEMORY_COUNTERS places WorkingSetSize immediately
            # after PeakWorkingSetSize in the existing client structure.
            rss, count = mem.rest[0] // 1024, n.value
        finally:
            native.winclient.close(proc)
    else:
        proc = Path('/proc') / str(pid)
        rss = next(int(x.split()[1]) for x in (proc/'status').read_text().splitlines() if x.startswith('VmRSS:'))
        count = len(list((proc/'fd').iterdir()))
    disk = sum(p.stat().st_size for p in app.root.rglob('*') if p.is_file())
    return dict(elapsed_ms=round((CLOCK()-start)*1000), rss_kib=rss, peak_kib=app.rss(),
                handles=count, disk_bytes=disk)


def growth(samples):
    x = [p['elapsed_ms']/60000 for p in samples]
    mean = sum(x)/len(x)
    dev = [v - mean for v in x]
    xx = sum(v*v for v in dev)

    def rate(field, scale):
        return sum(v*p[field] for v, p in zip(dev, samples)) / xx / scale

    return dict(rss_mib=rate('rss_kib', 1024), handles=rate('handles', 1),
                disk_mib=rate('disk_bytes', 1 << 20))


def inspect_plugin(app, ids, enabled=True):
    status = app.call('plugin', 'status')
    check(status['ready'] == enabled and not status['needs_restart'] and
          status['binding']['providers'] == ids and len(status['releases']) == len(ids), 'plugin state')
    return status['observations'][ids[0]]['generation']


def check_idle(idle, seconds, rates):
    check(idle[-1]['elapsed_ms'] >= seconds*1000 and
          idle[-1]['handles']-idle[0]['handles'] <= LIFE['idle_extra_handles'] and
          all(rates[k] <= LIFE['max_idle_' + k + '_per_minute'] for k in rates), 'idle budget')


def check_resources(profile):
    samples = profile['samples']
    life = profile.get('lifecycle', {})
    all_samples = samples + life.get('active', []) + life.get('idle', [])
    check(len(samples) == len(profile['requests']) + 3 and
          all(0 < s['rss_kib'] <= s['peak_kib'] <= LIFE['peak_rss_kib'] and
              0 < s['handles'] <= LIFE['peak_handles'] and s['disk_bytes'] > 0 and
              s['disk_bytes']-samples[0]['disk_bytes'] <= LIFE['max_disk_growth_mib'] << 20
              for s in all_samples), 'Host resources')


def lifecycle(app, ids, packages, seconds, expected_ops, report, *, sampler=None):
    duration = LIFE['cycle_seconds']
    loops = seconds // duration
    check(loops * duration == seconds and
          loops == LIFE['cycles_per_period'] * seconds // LIFE['active_seconds'], 'cycles')
    report.update(active_seconds=seconds, idle_seconds=seconds, cycles=[], active=[], idle=[])
    target = ids[0]
    seen = {inspect_plugin(app, ids)}
    start = CLOCK()
    report['active'].append(process_sample(app, start))
    for i in range(loops):
        expected = 2 + 2*i
        blocked = (app.window() + secrets.token_hex(16), 'disabled-' + str(i))
        off = CLOCK()
        app.apply(action='disable', plugin_id=target, expected_revision=str(expected))
        inspect_plugin(app, ids, False)
        app.put(*blocked, PAYLOAD, error='DEPENDENCY_BLOCKED')
        check_rejected(app, [blocked])
        activate = CLOCK()
        native.activate(app, packages[target], revision=str(expected+1))
        ready = CLOCK()
        gen = inspect_plugin(app, ids)
        check(gen and gen not in seen, 'reused generation')
        seen.add(gen)
        row = burst(app, f'cycle-{i+1}', LIFE['concurrency'], LIFE['requests_per_cycle'],
                    expected_ops, sampler=sampler)
        row.update(disable_check_ms=(activate-off)*1000, activation_ms=(ready-activate)*1000)
        report['cycles'].append(row)
        check(row['activation_ms'] <= LIFE['activation_deadline_ms'] and row['passed'], 'cycle budget')
        left = start + duration*(i+1) - CLOCK()
        check(left > 0, 'reactivation exceeded interval')
        time.sleep(left)
        report['active'].append(process_sample(app, start))
    report['unique_generations'] = len(seen)
    report['active_growth_per_minute'] = growth(report['active'])
    report['before_idle'] = effects(app, expected_ops)
    start = CLOCK()
    for offset in range(0, seconds + 1, LIFE['idle_sample_seconds']):
        time.sleep(max(0, start+offset-CLOCK()))
        report['idle'].append(process_sample(app, start))
    idle = report['idle']
    rates = growth(idle)
    report['idle_growth_per_minute'] = rates
    check_idle(idle, seconds, rates)


def run_profile(root, binary, profile, packages, seconds, result, *, sampler=None):
    ids = CHAIN[profile]
    optional = profile != 'builtin'
    flags = ['--processors'] if optional else []
    root.mkdir()
    app = native.Host(root, binary)
    seed(app)
    start = CLOCK()
    result.update(providers=ids, passed=False, requests=[], samples=[], shutdown_ms=[])
    samples = result['samples']
    expected = {}
    with app.running(*flags):
        samples.append(process_sample(app, start))
        if optional:
            for name in ids:
                app.apply(**packages[name])
                native.activate(app, packages[name])
            app.apply(action='bind', mode='single' if len(ids) == 1 else 'pipeline',
                      providers=ids, expected_revision='1')
            inspect_plugin(app, ids)
        result['oversized'] = oversized(app)
        result['seed'] = effects(app, expected)
        first = app.window() + secrets.token_hex(16)
        save(app, first, 'replay')
        expected['replay'] = first
        for clients in LOAD['concurrency']:
            for repeat in range(1, LOAD['repetitions'] + 1):
                label = f'c{clients}-r{repeat}'
                for name, count in [(label+'-warm', LOAD['warmup_requests']), (label, LOAD['measured_requests'])]:
                    row = burst(app, name, clients, count, expected)
                    result['requests'].append(row)
                    samples.append(process_sample(app, start))
                    check(row['passed'], 'load budget ' + name)
        result['after_load'] = effects(app, expected)
        if profile == 'pipeline':
            result['lifecycle'] = {}
            lifecycle(app, ids, packages, seconds, expected, result['lifecycle'], sampler=sampler)
        save(app, first, 'replay')
        result['after_replay'] = effects(app, expected)
        samples.append(process_sample(app, start))
        stop = CLOCK()
    result['shutdown_ms'].append((CLOCK()-stop)*1000)
    with app.running(*flags):
        if optional:
            inspect_plugin(app, ids)
        else:
            check(not app.sql("SELECT name FROM sqlite_schema WHERE name LIKE 'plugin_%'") and
                  not Path(str(app.db) + '.plugins').exists(), 'default created processor state')
        save(app, first, 'replay')
        result['after_restart'] = effects(app, expected)
        samples.append(process_sample(app, start))
        stop = CLOCK()
    result['shutdown_ms'].append((CLOCK()-stop)*1000)
    check(max(result['shutdown_ms']) <= LIFE['shutdown_ms'], 'stop budget')
    check_resources(result)
    result['passed'] = True


def counts(total):
    seeds = LOAD['initial_records']
    return dict(records=seeds + total, receipts=total, matching=total, checked_seeds=seeds, checked_intents=total)


def workload_plan():
    return [(f'c{c}-r{r+1}'+suffix, c, LOAD[count])
            for c in LOAD['concurrency'] for r in range(LOAD['repetitions'])
            for suffix,count in [('-warm','warmup_requests'), ('','measured_requests')]]


def ordered_ms(times):
    return (0 < times['p50_ms'] <= times['p95_ms'] <= times['p99_ms'] <= times['p100_ms']
            and math.isfinite(times['p100_ms']))


def check_rounds(rows, expected, *, diagnostic=False):
    """Diagnostics must retain actual failed groups. The native gate requires every group to pass."""
    for (name, clients, count), r in zip(expected, rows, strict=True):
        check((r['name'],r['clients'],r['requests']) == (name, clients, count) and
              len(r['wave_accepted']) * clients == count and
              all(LOAD['burst']['minimum_accepted_per_wave'] <= n <= clients
                  for n in r['wave_accepted']) and sum(r['wave_accepted']) == r['accepted'] and
              r['accepted'] + r['rejected'] == count and
              bool(r['rejected']) == bool(r['denied_ms']) == bool(r['retry_ms']) and
              all(n > 0 for n in r['reasons'].values()) and
              r['rejected'] == r['retried'] == sum(r['reasons'].values()) and
              (not r['rejected'] or clients == LOAD['burst']['concurrency'] and
               set(r['reasons']) <= set(LOAD['burst']['allowed_reasons'])) and
              r['errors'] == LOAD['unexpected_errors'], name)
        timing = r['timing']
        offsets = timing['reply_offsets_ms']
        check(all(0 <= timing[k] < math.inf for k in ('user_ms','kernel_ms')) and
              1 <= timing['slowest_wave'] <= len(r['wave_accepted']) and
              len(offsets) == clients and offsets == sorted(offsets) and
              0 < offsets[0] <= offsets[-1] <= r['seconds']*1000 and
              offsets[-1] >= max(r['success_ms']['p100_ms'], r['denied_ms'].get('p100_ms', 0)),
              'wave timing')
        limit = LOAD['burst'] if clients == LOAD['burst']['concurrency'] else LOAD
        check(0 < r['seconds'] < math.inf and r['accepted'] / r['seconds'] == r['accepted_per_second'],
              'accepted throughput')
        within = (r['seconds'] <= LOAD['maximum_seconds'] and
                  r['accepted_per_second'] >= LOAD['throughput_accepted_per_second'])
        for k in ('success_ms', 'denied_ms', 'retry_ms'):
            times = r[k]
            if not times and k != 'success_ms':
                continue
            check(ordered_ms(times), 'latency order')
            if k != 'retry_ms':
                within = within and times['p95_ms'] <= limit['p95_ms'] and times['p99_ms'] <= limit['p99_ms']
        check(r['passed'] is within and (within or diagnostic), 'load budget ' + name)


def wave_tools():
    return runpy.run_path(str(SPEC.with_name('processor_waves.py')))


def validate(report, *, wave_device=None):
    """Cross-check the recorded workload, including every rejected intent."""
    check(report['receipt_controls'] == receipt_controls(), 'receipt controls')
    clock = report['clock']
    check(clock['name'] == 'perf_counter' and clock['monotonic'] and not clock['adjustable'] and
          clock['implementation'] and 0 < clock['resolution_seconds'] < .001, 'clock resolution')
    tools = wave_tools() if wave_device is not None else None
    check(('wave_clock' in report) == bool(tools) and (not tools or report['system'] == 'linux'),
          'processor observation mode')
    check(report['schema'] == (tools['SCHEMA'] if tools else 'fons.processor-measurements/v1') and
          report['arch'] == 'amd64' and report['gomaxprocs'] == 4 and
          report['system'] in ('linux', 'windows') and
          report['go'] == 'go version go1.26.0 ' + report['system'] + '/amd64' and
          (report['system'] == 'linux' or report['mode'] == 'short') and
          set(report['profiles']) == set(CHAIN) and report['mode'] in ('short', 'extended') and
          report['budget_sha256'] == digest(SPEC), 'report identity')
    plan = workload_plan()
    for profile, v in report['profiles'].items():
        check(v['passed'] and v['providers'] == CHAIN[profile] and
              v['oversized'] == OVERSIZED and (profile == 'pipeline') == ('lifecycle' in v) and
              len(v['shutdown_ms']) == 2 and 0 < min(v['shutdown_ms']) and
              max(v['shutdown_ms']) <= LIFE['shutdown_ms'], profile)
        check_resources(v)
        life = v.get('lifecycle', {})
        rows = v['requests'] + life.get('cycles', [])
        expected = plan.copy()
        if profile == 'pipeline':
            period = LIFE['extended_linux_seconds'] if report['mode']=='extended' else LIFE['active_seconds']
            n = period // LIFE['cycle_seconds']
            check(life['active_seconds'] == life['idle_seconds'] == period and
                  len(life['active']) == life['unique_generations'] == n+1 and
                  len(life['idle']) == period // LIFE['idle_sample_seconds'] + 1 and
                  all(life[k][-1]['elapsed_ms'] >= period*1000 for k in ('active','idle')) and
                  life['before_idle'] == v['after_restart'], 'lifecycle totals')
            check(all(0 < c['activation_ms'] <= LIFE['activation_deadline_ms'] and
                      c['disable_check_ms'] > 0 for c in life['cycles']), 'activation budget')
            for phase in ('active', 'idle'):
                samples = life[phase]
                check(all(a['elapsed_ms'] < b['elapsed_ms'] for a, b in zip(samples, samples[1:])),
                      'non-increasing sample times')
                rates = life[phase+'_growth_per_minute']
                computed = growth(samples)
                check(set(rates) == set(computed) and
                      all(math.isclose(rates[k], computed[k], rel_tol=1e-9, abs_tol=1e-9)
                          for k in rates), 'growth mismatch')
            check_idle(life['idle'], period, life['idle_growth_per_minute'])
            expected.extend((f'cycle-{i+1}', LIFE['concurrency'], LIFE['requests_per_cycle']) for i in range(n))
        check(len(v['requests']) == len(plan) and len(rows) == len(expected), 'missing load round')
        check_rounds(rows, expected)
        check(all('waves' not in r['timing'] for r in v['requests']), 'unexpected foreground observer')
        for r in life.get('cycles', []):
            if tools:
                tools['validate'](report['wave_clock'], wave_device, r)
            else:
                check('waves' not in r['timing'], 'unexpected wave observer')
        for phase, total in [('seed',0), ('after_load',1+sum(row[2] for row in plan)),
                             ('after_replay',1+sum(row[2] for row in expected)),
                             ('after_restart',1+sum(row[2] for row in expected))]:
            check(v[phase] == counts(total), 'record counts')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--go', default=os.environ.get('FONS_GO','go'))
    parser.add_argument('--f2a', type=Path, required=True, help='successful F2a output directory')
    parser.add_argument('--out', type=Path, required=True, help='new file outside the working tree')
    parser.add_argument('--extended', action='store_true', help='30 min active, 30 min idle on Linux')
    parser.add_argument('--runner-data', action='store_true',
                        help='place new Host data on the separate Windows runner NTFS volume')
    parser.add_argument('--wave-device', help='Linux diagnostic only, parent block device for the data directory')
    args = parser.parse_args()
    if args.wave_device is not None and sys.platform != 'linux':
        parser.error('--wave-device requires Linux')
    if args.runner_data and not WINDOWS:
        parser.error('--runner-data requires a Windows runner')
    source, out = args.f2a.resolve(), args.out.resolve()
    go = shutil.which(args.go)
    if (not go or out.is_relative_to(ROOT) or not out.parent.is_dir() or
            WINDOWS and args.extended or sys.platform not in ('win32','linux')):
        parser.error('Specify a native Go toolchain and a new external report path. Extended runs require Linux.')
    os.chdir(ROOT)
    os.environ.update(GOMAXPROCS='4', GOTOOLCHAIN='local', FONS_GO=go)
    system = 'windows' if WINDOWS else 'linux'
    seconds = LIFE['extended_linux_seconds'] if args.extended else LIFE['active_seconds']

    def output(*argv):
        return subprocess.check_output(argv, text=True).strip()

    check((native.winclient.check_native() if WINDOWS else platform.machine() == 'x86_64') and
          output(go, 'version') == 'go version go1.26.0 ' + system + '/amd64', 'unsupported toolchain')
    machine = json.loads(output('node', '-e',
        'const os=require("node:os");console.log(JSON.stringify({cpu:os.cpus()[0].model,'
        'memory_bytes:os.totalmem(),parallelism:os.availableParallelism()}))'))
    minimum = json.loads((SPEC.parent/'budget.json').read_bytes())['platform'][system]
    check(machine['memory_bytes'] >= minimum['ram_minimum_mib'] << 20 and
          machine['parallelism'] >= minimum['logical_minimum'] and
          (not WINDOWS or sys.getwindowsversion().build == minimum['build']), 'native machine')
    commit = output('git', 'rev-parse', 'HEAD')
    inputs = F2A['source_index']()
    parent = json.loads((source/'run.json').read_bytes())
    check(parent['commit'] == commit and parent['system'] == sys.platform and parent['verdict'] == 'passed'
          and parent['budget_runs'] >= 3 and digest(source/'sources.json') == parent['sources_sha256']
          and inputs == json.loads((source/'sources.json').read_bytes()) and not output('git','status','--porcelain'),
          'matching clean F2a candidate required')
    volume = RUNNER_VOLUME if args.runner_data else None
    check(parent.get('budget_data_volume') == volume and
          all(r.get('data_volume') == volume for r in [parent['performance'], *parent['repeat_performance']]),
          'F2a and A12 require the same processor data placement')
    check(BUDGET['schema'] == 'fons.processor-load/v1' and
          all(digest(ROOT/file) == expected for file,expected in BUDGET['locks'].items()) and
          set(OVERSIZED) == set(map(str, LOAD['rejected_bytes'])) and
          LOAD['burst']['retry_repetitions'] == 1 and LOAD['unexpected_errors'] == 0 and
          LOAD['p95_ms'] == F1['thresholds']['p95_ms'] and LOAD['p99_ms'] == F1['thresholds']['p99_ms'],
          'budget mismatch')
    timer = time.get_clock_info('perf_counter')
    clock = dict(name='perf_counter', implementation=timer.implementation, monotonic=timer.monotonic,
                 adjustable=timer.adjustable, resolution_seconds=timer.resolution)
    report = dict(schema='fons.processor-measurements/v1', clock=clock, mode='extended' if args.extended else 'short',
                  commit=commit, budget_sha256=digest(SPEC), f2a_sha256=digest(source/'run.json'),
                  sources_sha256=parent['sources_sha256'], started_at=now(), machine=machine,
                  system=system, os_release=platform.version(), arch='amd64', gomaxprocs=4,
                  go=parent['go'], binaries=parent['binaries'], profiles={}, verdict='failed')
    out.touch(exist_ok=False)
    try:
        report['receipt_controls'] = receipt_controls()
        with ExitStack() as stack:
            path = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix='p3-'))).resolve()
            data = path
            if args.runner_data:
                root = native.runner_directory()
                data = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix='p3-data-', dir=root))).resolve()
                report['data_volume'] = native.winclient.volume_role(data)
                check(data.parent == root and report['data_volume'] == volume, 'unexpected data location')
            sampler = None
            if args.wave_device is not None:
                tools = wave_tools()
                sampler = tools['Sampler'](data, args.wave_device)
                report.update(schema=tools['SCHEMA'], wave_clock=sampler.metadata)
            bins = {}
            for key, flags in [('default', []), ('processors', ['-tags','fons_wasm'])]:
                bins[key] = path / (key + ('.exe' if WINDOWS else ''))
                subprocess.run([go, 'build', *flags, '-trimpath', '-buildvcs=false', '-ldflags=-s -w',
                                '-o', bins[key], './cmd/fons'], check=True, timeout=600)
                check(digest(bins[key]) == parent['binaries'][key]['sha256'], 'different Host ' + key)
            packages = {k:native.build(path/k, k.split('.')[-1], k) for k in CHAIN['pipeline']}
            report['release_pins'] = {k:entry['release'] for k,entry in packages.items()}
            check(report['release_pins'] == parent['performance']['release_pins'], 'guest drift')
            for name in ('builtin', 'single', 'pipeline'):
                print('Running native processor load', name, flush=True)
                report['profiles'][name] = {}
                binary = bins['default' if name == 'builtin' else 'processors']
                run_profile(data/name, binary, name, packages, seconds, report['profiles'][name],
                            sampler=sampler)
                F2A['save'](out, report)
        check(inputs == F2A['source_index']() and not output('git','status','--porcelain'), 'source drift')
        validate(report, wave_device=args.wave_device)
        report['verdict'] = 'passed'
    finally:
        report['finished_at'] = now()
        F2A['save'](out, report)
        print('Processor load', report['verdict'], out, flush=True)


if __name__ == '__main__':
    main()
