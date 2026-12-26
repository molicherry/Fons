"""CLI and one-frame local transport checks against real foreground Hosts."""
import concurrent.futures
import hashlib
import json
import math
import os
from pathlib import Path
import secrets
import shutil
import socket
import sqlite3
import struct
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager, closing, ExitStack

if sys.platform == 'win32':
    import winclient

ROOT = Path(__file__).resolve().parents[2]
COMMAND = {'command_id': 'example.transform.put', 'contract_version': '1.0.0'}


def check(ok, details):
    if not ok:
        raise AssertionError(details)


def read_exact(stream, size):
    data = stream.read(size)
    check(len(data) == size, 'truncated frame')
    return data


class Host:
    def __init__(self, root, binary, *, initialize=True):
        self.root = root
        self.db = root / 'app.sqlite'
        self.cli = [binary, '--json', '--config', root / 'bootstrap.json']
        if initialize:
            self.call('init', '--app-id', 'test-app', '--database', 'sqlite', '--location', 'app.sqlite')
        canonical = str(self.db.resolve())
        if sys.platform == 'win32':
            token = hashlib.sha256(canonical.lower().encode()).hexdigest()[:32]
            self.address = r'\\.\pipe\fons-' + token
        else:
            token = hashlib.sha256(canonical.encode()).hexdigest()[:16]
            self.address = str(root / ('.fons-' + token) / 'control.sock')
        self.process = None

    def call(self, *args, payload=None, error=None, exit_code=0):
        proc = subprocess.run([*self.cli, *args], capture_output=True, timeout=75 if 'database' in args else 12, text=True, encoding='utf-8',
                              input=json.dumps(payload) if payload is not None else None)
        response = json.loads(proc.stdout)
        if error:
            check(proc.returncode != 0 and not response['ok'] and response['error']['code'] == error, response)
            return response['error']
        check(proc.returncode == exit_code and response['ok'], response)
        return response['result']

    def rpc(self, method, params, deadline=3, timings=None):
        request_id = secrets.token_hex(16)
        body = json.dumps(dict(protocol='fons-control/v1', request_id=request_id, method=method,
                               params=params), separators=(',', ':')).encode()
        frame = struct.pack('!I', len(body)) + body
        if sys.platform == 'win32':
            r = json.loads(winclient.exchange(self.address, self.process.pid, frame, deadline, timings))
        else:
            with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
                s.settimeout(deadline)
                s.connect(self.address)
                s.sendall(frame)
                with s.makefile('rb') as stream:
                    size, = struct.unpack('!I', read_exact(stream, 4))
                    check(0 < size <= 1048576, 'response frame size')
                    r = json.loads(read_exact(stream, size))
        check(r['protocol'] == 'fons-control/v1' and r['request_id'] == request_id, 'response identity')
        return r

    @contextmanager
    def running(self, *flags):
        # A failed Host must be able to finish a stack trace even when nobody
        # is reading its diagnostics during the run.
        with tempfile.TemporaryFile() as log, subprocess.Popen(
                [*self.cli, 'start', *flags], stdout=log, stderr=subprocess.STDOUT) as proc:
            self.process = proc
            try:
                deadline = time.monotonic() + 50
                while time.monotonic() < deadline:
                    if proc.poll() is not None:
                        raise RuntimeError('Host stopped before readiness')
                    try:
                        status = self.rpc('host.status', {})
                    except (FileNotFoundError, ConnectionRefusedError):
                        time.sleep(.025)
                        continue
                    check(status['ok'], status)
                    break
                else:
                    raise TimeoutError('Host readiness')
                yield
                self.call('stop', '--timeout-ms', '5000')
                check(proc.wait(timeout=8) == 0, 'Host shutdown')
            except Exception as exc:
                exc.add_note(f'Host exit before cleanup: {proc.poll()}')
                if proc.poll() is not None:
                    log.seek(0)
                    exc.add_note(log.read(4096).decode(errors='replace'))
                raise
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait(timeout=5)
                self.process = None

    def apply(self, *, error=None, **change):
        change.setdefault('operation_id', secrets.token_hex(16))
        result = self.call('plugin', 'apply', '--input', '-', payload=change, error=error)
        if not error:
            check(result['operation_id'] == change['operation_id'] and result['effective']
                  and result['state'] == 'succeeded', result)
        return result

    def sql(self, query):
        with closing(sqlite3.connect(self.db.as_uri() + '?mode=ro', uri=True)) as conn:
            return conn.execute(query).fetchall()

    def window(self):
        r = self.rpc('command.window', dict(COMMAND, input=dict(record_id='window', text='a', expected_revision='0')))
        check(r['ok'], r)
        return r['result']['window_epoch'] + '.' + r['result']['now_ms'] + '.'

    def put(self, op, record, text, revision='0', error=None, deadline=3, timings=None):
        params = dict(COMMAND, operation_id=op, input=dict(record_id=record, expected_revision=revision, text=text))
        r = self.rpc('command.invoke', params, deadline, timings)
        if error:
            check(not r['ok'] and r['error']['code'] == error and r['result'] is None, r)
            return
        check(r['ok'] and r['result']['operation_id'] == op and r['result']['outcome'] == 'succeeded', r)
        return r['result']['value']

    def rss(self):
        if sys.platform == 'win32':
            return winclient.peak_kib(self.process.pid)
        for line in Path(f'/proc/{self.process.pid}/status').read_text().splitlines():
            if line.startswith('VmHWM:'):
                return int(line.split()[1])
        raise RuntimeError('Host VmHWM unavailable')


def build(directory, operation, plugin_id, *, root=ROOT):
    command = [sys.executable, root / 'scripts/build-processor.py', operation, directory, '--id', plugin_id]
    return json.loads(subprocess.check_output(command, timeout=90))


def check_exported_pins(path, expected):
    # Give the independent Go project just its sources and owner contracts.
    export = path / 'export'
    for name in ('examples/processors/go.mod', 'examples/processors/main.go',
                 'examples/headless/contracts/text.schema.json', 'examples/headless/contracts/config.schema.json',
                 'scripts/build-processor.py'):
        (export / name).parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(ROOT / name, export / name)
    for name, pin in expected.items():
        built = build(export / name, name.split('.')[-1], name, root=export)
        check(built['release'] == pin, f'{name} changed when built outside the checkout')


def activate(host, install, revision='1', **options):
    return host.apply(action='activate', plugin_id=install['plugin_id'], release=install['release'],
                      expected_revision=revision, **options)


def incompatible_release(source, directory):
    """A well-formed, pinned empty Wasm module without a command entry point."""
    shutil.copytree(source['directory'], directory)
    data = b'\x00asm\x01\x00\x00\x00'
    (directory / 'processor.wasm').write_bytes(data)
    path = directory / 'integrity.json'
    inventory = json.loads(path.read_bytes())
    inventory['files']['processor.wasm'] = dict(sha256=hashlib.sha256(data).hexdigest(), size=str(len(data)))
    path.write_bytes(json.dumps(inventory, sort_keys=True).encode())
    return dict(source, directory=str(directory), operation_id='incompatible',
                release='sha256:' + hashlib.sha256(path.read_bytes()).hexdigest())


def measure(host, budget):
    work = budget['workload']
    limits = budget['thresholds']
    window = host.window()
    payload = 'a' * work['text_bytes']
    deadline = budget['limits']['command_deadline_ms'] / 1000

    count = work['measured_commands']
    phases = [{} for _ in range(count)] if sys.platform == 'win32' else []

    def invoke(i):
        start = time.perf_counter()
        key = 'row-' + str(i)
        try:
            value = host.put(window + secrets.token_hex(16), key, payload, deadline=deadline,
                             timings=phases[i] if phases and i >= 0 else None)
        except Exception as exc:
            exc.add_note(f'Command {i}, Host exit={host.process.poll()}, elapsed_ms={(time.perf_counter() - start) * 1000:.2f}')
            raise
        check(value == dict(record_id=key, revision='1', text=payload.upper()), 'incorrect result')
        finished = time.perf_counter()
        if phases and i >= 0:
            phases[i]['finished'] = finished
        return (finished - start) * 1000

    for index in range(work['warmup_commands']):
        invoke(-index - 1)
    before = winclient.counters(host.process.pid) if phases else None
    with concurrent.futures.ThreadPoolExecutor(max_workers=work['concurrency']) as clients:
        start = time.perf_counter()
        latencies = sorted(clients.map(invoke, range(count)))
        seconds = time.perf_counter() - start
    after = winclient.counters(host.process.pid) if phases else None
    peak = host.rss()
    total = count + work['warmup_commands']
    check(host.sql('SELECT count(*) FROM example_transform_records') == [(total,)], 'record count')
    check(host.sql('SELECT count(*) FROM fons_command_receipts') == [(total,)], 'receipt count')
    metrics = {f'p{p}_ms': latencies[math.ceil(p / 100 * count) - 1] for p in [50, 95, 99]}
    if phases:
        metrics['counter_delta'] = winclient.usage(before, after)
        stamps = sorted(sample['finished'] for sample in phases)
        # Elapsed wall time of every twentieth completion. No extra polling
        # or synchronization while requests are in flight.
        metrics['every_20_completions_ms'] = [round((t - start) * 1000, 3) for t in stamps[19::20]]
        metrics['named_pipe_ms'] = {}
        for name in ('connect', 'write', 'response'):
            values = sorted(sample[name] for sample in phases)
            metrics['named_pipe_ms'][name] = dict(p95=values[math.ceil(.95 * count) - 1], maximum=values[-1])
    metrics.update(max_rss_kib=peak, measured_seconds=seconds, throughput_per_second=count / seconds,
                   records=total, receipts=total, errors=0)
    metrics['passed'] = within_budget(metrics, limits)
    return metrics


def within_budget(metrics, limits):
    return (metrics['p95_ms'] <= limits['p95_ms'] and metrics['p99_ms'] <= limits['p99_ms']
            and metrics['throughput_per_second'] >= limits['throughput_per_second']
            and metrics['max_rss_kib'] <= limits['max_rss_kib'] and metrics['errors'] == limits['errors'] == 0)


RUNNER_VOLUME = dict(filesystem='NTFS', system=False, runner=True)


def runner_directory():
    check(sys.platform == 'win32', 'Windows runner required')
    root = Path(os.environ['RUNNER_TEMP']).resolve(strict=True)
    check(not root.is_relative_to(ROOT) and winclient.volume_role(root) == RUNNER_VOLUME,
          'separate NTFS runner directory outside checkout required')
    return root


def budget_checks(base_binary, tagged_binary, results=None, *, data_parent=None):
    config = json.loads((ROOT / 'tests/f2a/budgets.json').read_bytes())
    raw = (ROOT / config['base_budget']).read_bytes()
    check(hashlib.sha256(raw).hexdigest() == config['base_budget_sha256'], 'F1 budget changed')
    budget = json.loads(raw)
    if results is None:
        results = {}
    results.update(workload=budget['workload'], thresholds=budget['thresholds'], runs={})
    with ExitStack() as stack:
        path = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix='f2a-'))).resolve()
        stores = path
        if data_parent is not None:
            check(sys.platform == 'win32', 'Windows measurement directory required')
            stores = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix='data-', dir=data_parent))).resolve()
            results['data_volume'] = winclient.volume_role(stores)
            check(stores.parent == data_parent and not stores.is_relative_to(ROOT), 'unexpected data location')
        artifacts = {name: build(path / name, name.split('.')[-1], name)
                     for name in sorted(set(sum(config['chains'].values(), []))) if name != 'builtin.ascii'}
        results['release_pins'] = {k: v['release'] for k, v in artifacts.items()}
        check_exported_pins(path, results['release_pins'])
        results['exported_pins_match'] = True
        for kind, ids in config['chains'].items():
            optional = kind != 'builtin'
            root = stores / kind
            root.mkdir()
            app = Host(root, tagged_binary if optional else base_binary)
            with app.running(*(['--processors'] if optional else [])):
                activation_ms = []
                if optional:
                    for name in ids:
                        app.apply(**artifacts[name])
                        start = time.perf_counter()
                        activate(app, artifacts[name])
                        activation_ms.append(1000 * (time.perf_counter() - start))
                    app.apply(action='bind', mode='single' if len(ids) == 1 else 'pipeline',
                              providers=ids, expected_revision='1')
                    check(app.call('plugin', 'status')['binding']['providers'] == ids, 'actual chain')
                else:
                    check(app.sql("SELECT name FROM sqlite_schema WHERE name LIKE 'plugin_%' OR name IN ('extension_binding_members','capability_grants')") == [], 'default created plugin tables')
                    check(not Path(str(app.db) + '.plugins').exists(), 'default created plugin directory')
                doctor = app.call('doctor')
                check(doctor['journal_mode'] == 'wal' and doctor['synchronous'] == 'FULL'
                      and doctor['foreign_keys'] and doctor['arch'] == 'amd64', doctor)
                try:
                    run = measure(app, budget)
                except Exception as exc:
                    failure = dict(providers=ids, passed=False, error=type(exc).__name__)
                    if isinstance(exc, TimeoutError):
                        failure['detail'] = str(exc)
                    results['runs'][kind] = failure
                    raise
                run.update(providers=ids, cold_activation_ms=activation_ms)
                print(kind, run, flush=True)
                results['runs'][kind] = run
    return results


def functional_checks(binary):
    """Use the installed CLI for control and one-shot local RPC for commands."""
    with tempfile.TemporaryDirectory(prefix='f2a-') as directory:
        root = Path(directory).resolve()
        app = Host(root, binary)
        trim, wrap, lookup, final = ['example.' + op for op in ('trim', 'wrap', 'lookup', 'final')]
        packages = {name: build(root / name, name.split('.')[-1], name) for name in [trim, wrap, lookup, final]}
        upgrade = build(root / 'replacement', 'lower', wrap)
        incompatible = incompatible_release(packages[wrap], root / 'incompatible')

        def bind(revision, *ids, error=None, mode='pipeline'):
            return app.apply(action='bind', mode=mode, providers=ids, expected_revision=str(revision), error=error)

        def grant(revision, policy=None):
            grants = []
            if policy:
                params = {'record_ids': ['B']} if policy == 'records' else {}
                grants.append(dict(query_id='example.transform.get', contract_version='1.0.0',
                                   scope_policy_id=policy, scope_params=params))
            return app.apply(action='grant', plugin_id=lookup, expected_revision=str(revision), grants=grants)

        def facts(count):
            check(app.sql('SELECT count(*) FROM example_transform_records') == [(count,)], 'record count')
            check(app.sql('SELECT count(*) FROM fons_command_receipts') == [(count,)], 'receipt count')

        with app.running():
            app.call('plugin', 'status', error='UNSUPPORTED_VERSION')
            check('processors_ready' not in app.call('status'), 'disabled profile published processor status')
            check(app.sql('SELECT framework_schema FROM fons_meta') == [(1,)], 'unexpected upgrade')
            check(not Path(str(app.db) + '.plugins').exists(), 'disabled profile has artifacts')

        with app.running('--processors'):
            check(app.call('status')['processors_ready'], 'initial builtin not ready')
            check(app.sql('SELECT framework_schema FROM fons_meta') == [(2,)], 'migration missing')
            check(app.call('plugin', 'status')['binding']['providers'] == ['builtin.ascii'], 'lost F1 binding')
            prefix = app.window()

            def uid():
                return prefix + secrets.token_hex(16)

            app.apply(**packages[trim], grants=[], error='INVALID_ARGUMENT')
            for package in packages.values():
                app.apply(**package)
            app.apply(**packages[trim])
            app.apply(**dict(packages[trim], directory=str(root)), error='CONFLICT')
            check(app.sql('SELECT count(*) FROM plugin_releases') == [(4,)], 'duplicate release')
            check(app.sql("SELECT count(*) FROM plugin_activations WHERE desired='disabled'") == [(4,)],
                  'install activated code')
            check(app.sql("SELECT count(*) FROM capability_grants WHERE revision=1 AND grants_json='[]'") == [(4,)],
                  'install implicitly granted permissions')
            check(app.sql('SELECT count(*) FROM plugin_observations WHERE applied_config_revision IS NOT NULL '
                          'OR applied_grant_revision IS NOT NULL') == [(0,)], 'install claimed applied grants')
            activate(app, packages[lookup], operation_id='no-grant', error='FORBIDDEN')
            failed = app.call('operation', 'get', '--operation-id', 'no-grant', exit_code=3)
            check(failed['state'] == 'failed' and failed['error_code'] == 'FORBIDDEN'
                  and not failed['effective'], failed)
            activate(app, packages[trim])
            activate(app, packages[wrap])
            check(app.sql("SELECT count(*) FROM plugin_observations WHERE state='ready' AND "
                          "json_extract(contribution_states_json,'$.normalize')='ready'") == [(2,)],
                  'missing applied contribution')
            bind(1, mode='pipeline', error='INVALID_ARGUMENT')
            bind(1, trim, trim, error='INVALID_ARGUMENT')
            bind(1, trim, wrap, mode='single', error='INVALID_ARGUMENT')
            bind(1, trim, mode='aggregate', error='INVALID_ARGUMENT')
            bind(1, 'unknown', error='DEPENDENCY_BLOCKED')
            bind(1, trim, wrap)
            bind(1, wrap, trim, error='CONFLICT')
            check(app.put(uid(), 'first', ' ab ')['text'] == '[ab]', 'pipeline order')
            for action, revision in [('disabled', '1'), ('enabled', '2')]:
                app.call('module', 'set', '--module', 'example.transform', '--desired', action,
                         '--expected-revision', revision, '--operation-id', 'module-' + action)
                check(app.call('plugin', 'status')['ready'] == (action == 'enabled'), 'owner readiness ignored')
                if action == 'disabled':
                    app.put(uid(), 'disabled-owner', 'never', error='NOT_READY')
                    facts(1)
            running = app.call('plugin', 'status')['observations'][wrap]
            app.apply(**incompatible)
            activate(app, incompatible, revision='2', error='UNSUPPORTED_VERSION')
            stable = app.call('plugin', 'status')
            check(stable['ready'] and stable['plugins'][wrap]['release'] == packages[wrap]['release']
                  and stable['observations'][wrap] == running, 'bad candidate displaced the live generation')
            bind(2, wrap, trim)
            check(app.put(uid(), 'second', ' ab ')['text'] == '[ ab ]', 'reverse order')
            app.apply(action='disable', plugin_id=trim, expected_revision='2')
            app.put(uid(), 'blocked', 'never', error='DEPENDENCY_BLOCKED')
            facts(2)
            bind(3, 'builtin.ascii', mode='single')
            check(app.put(uid(), 'B', 'source')['text'] == 'SOURCE', 'explicit builtin')
            allowed = dict(query_id='example.transform.get', contract_version='1.0.0',
                           scope_policy_id='target', scope_params={})
            for invalid in (dict(query_id='example.transform.put'), dict(contract_version='2.0.0'),
                            dict(scope_policy_id='unrestricted'), dict(scope_params={'caller': 'admin'}),
                            dict(scope_policy_id='records', scope_params={'record_ids': ['B', 'B']})):
                app.apply(action='grant', plugin_id=lookup, expected_revision='1',
                          grants=[dict(allowed, **invalid)], error='INVALID_ARGUMENT')
            grant(1, 'target')
            app.apply(action='configure', plugin_id=lookup, expected_revision='1', config={'value': 'B'})
            activate(app, packages[lookup])
            bind(4, lookup, mode='single')
            read_id = uid()
            app.put(read_id, 'A', 'ask', error='FORBIDDEN')
            facts(3)
            grant(2, 'records')
            value = app.put(read_id, 'A', 'ask')
            check(value['text'] == 'SOURCEask', 'named read did not use approved record')
            app.put(read_id, 'A', 'different', error='CONFLICT')
            grant(3)
            app.put(uid(), 'denied', 'never', error='FORBIDDEN')
            check(not app.call('plugin', 'status')['ready'], 'revoked query left chain ready')
            check(not app.call('status')['processors_ready'], 'Host advertised a revoked chain')
            facts(4)
            app.apply(**upgrade)
            before = app.call('plugin', 'status')
            check(before['plugins'][wrap]['release'] == packages[wrap]['release'], 'install changed selection')
            activate(app, upgrade, revision='2')
            bind(5, wrap, mode='single')
            check(app.put(uid(), 'replacement', 'XY')['text'] == 'xy', 'release replacement')
            activate(app, packages[final])
            bind(6, final, wrap)
            app.put(uid(), 'partial', 'abort', error='INVALID_ARGUMENT')
            facts(5)
            bind(7, wrap, final)
            check(app.put(uid(), 'terminal', 'end')['text'] == 'END', 'owner plan')
            before = app.call('plugin', 'status')
            check(len(before['releases']) == 6, 'release history changed')
            facts(6)

        app.call('database', 'migrate', '--offline', '--source', 'primary', '--owner', 'fons.control',
                 '--operation-id', 'wrong-schema', error='UNSUPPORTED_VERSION')
        check(app.sql("SELECT count(*) FROM runtime_operations WHERE operation_id='wrong-schema'") == [(0,)],
              'incompatible maintenance staged an operation')
        with app.running('--processors', '--recovery'):
            check(not app.call('plugin', 'status')['ready'], 'recovery created processors')
            check(app.sql("SELECT count(*) FROM plugin_observations WHERE state='ready' "
                          "OR applied_grant_revision IS NOT NULL") == [(0,)], 'recovery claimed live grants')
            app.put(uid(), 'recovery', 'never', error='NOT_READY')
            activate(app, packages[final], revision='2', error='NOT_READY')
        with app.running('--processors'):
            after = app.call('plugin', 'status')
            check(after['binding'] == before['binding'] and after['ready'], 'restart lost selection')
            check(after['observations'][wrap]['generation'] != before['observations'][wrap]['generation'],
                  'restart reused a generation')
            check(app.put(read_id, 'A', 'ask') == value, 'replay changed a committed result')
            check(after['plugins'][lookup]['grant_revision'] == '4' and not after['plugins'][lookup]['grants'],
                  'restart revived a grant')
            facts(6)

        # The selected release becomes unavailable. Startup must not quietly
        # route the chain to the builtin or to the previous version.
        installed = Path(str(app.db) + '.plugins') / packages[final]['release'][7:] / 'processor.wasm'
        installed.write_bytes(b'corrupt fixture')
        with app.running('--processors'):
            check(not app.call('plugin', 'status')['ready'], 'corruption did not block readiness')
            app.put(uid(), 'broken', 'never', error='DEPENDENCY_BLOCKED')
            facts(6)
            def repair(index):
                return app.rpc('plugin.apply', dict(action='bind', mode='single', providers=['builtin.ascii'],
                                                   expected_revision='8', operation_id='repair-' + str(index)))

            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as clients:
                competing = list(clients.map(repair, [1, 2]))
            check(sorted('effective' if r['ok'] and r['result']['effective'] else r['error']['code']
                         for r in competing) == ['CONFLICT', 'effective'], competing)
            check(app.call('plugin', 'status')['binding']['revision'] == '9', 'multiple binding winners')
            check(app.put(uid(), 'repaired', 'ok')['text'] == 'OK', 'explicit repair')
            facts(7)
        return dict(records=7, receipts=7, installed_releases=6, binding_revision='9',
                    cases=['opt-in', 'install replay', 'separate activation', 'binding CAS', 'order', 'module readiness',
                           'disable', 'grant validation', 'authorization scope', 'revocation', 'replacement',
                           'candidate rejection', 'intermediate plan rejection', 'incompatible offline migration',
                           'restart', 'recovery', 'receipt replay', 'tamper and explicit repair', 'concurrent binding CAS'])
