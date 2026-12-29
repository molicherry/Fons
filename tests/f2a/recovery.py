"""Offline release and artifact checks against independent executable processes."""
import hashlib
import json
from pathlib import Path
import secrets
import tempfile

from native import Host, build, check


def pin(path):
    return 'sha256:' + hashlib.sha256(path.read_bytes()).hexdigest()


def restore(app, bundle, action, manifest, *extra, error=None):
    return app.call('database', action, '--bundle', bundle, '--location', 'app.sqlite',
                    '--manifest-pin', manifest, *extra, error=error)


def backup(app, bundle, *extra, error=None):
    return app.call('database', 'backup', '--out', bundle, '--operation-id', 'capture', *extra, error=error)


def identities(app):
    return app.sql('SELECT storage_identity,owner_lineage,host_epoch,window_epoch '
                   'FROM fons_ownership CROSS JOIN fons_idempotency_windows')[0]


def verify_copy(app, old):
    new = identities(app)
    check(old[0] == new[0] and all(x != y for x, y in zip(old[1:], new[1:])), 'authority reused')
    check(app.sql('SELECT count(*) FROM module_observations') == [(0,)], 'restored volatile module')
    check(app.sql('PRAGMA integrity_check') == [('ok',)] and not app.sql('PRAGMA foreign_key_check'), 'invalid DB')


def checks(default, binary, previous=None):
    with tempfile.TemporaryDirectory(prefix='f2a-dr-') as temp:
        root = Path(temp).resolve()

        def target(name, exe=binary):
            return Host(root / name, exe, initialize=False)

        def new(name, exe):
            (root / name).mkdir()
            return Host(root / name, exe)

        def assert_unpublished(app):
            check(not app.root.exists(), f'rejected input created {app.root}')

        f1 = new('old', default)
        with f1.running():
            key = f1.window() + secrets.token_hex(16)
            fact = f1.put(key, 'original', 'test')
        f1_source = identities(f1)
        before = root / 'before'
        backup(f1, before)
        first = pin(before / 'manifest.json')
        check(json.loads((before / 'manifest.json').read_bytes())['version'] == 'fons-backup/v1', 'F1 changed')
        for name, source, digest, code in [('wrong-release', pin(binary), first, 'UNSUPPORTED_VERSION'),
                                           ('wrong-manifest', pin(default), pin(binary), 'INVALID_ARGUMENT')]:
            bad = target(name)
            restore(bad, before, 'upgrade', digest, '--from-release', source, error=code)
            assert_unpublished(bad)
        app = target('upgrade')
        report = restore(app, before, 'upgrade', first, '--from-release', pin(default))
        check(report['builtin_release'] == pin(binary) and report['framework_schema'] == 2, report)
        verify_copy(app, f1_source)
        check(identities(f1) == f1_source, 'upgrade mutated original')
        check(f1.sql('SELECT framework_schema FROM fons_meta') == [(1,)], 'source migrated')
        check(app.sql('SELECT revision FROM module_selections') == [(2,)], 'missing release revision')
        rolled = target('rollback')
        report = restore(rolled, before, 'rollback', first, '--to-release', pin(default))
        check(report['framework_schema'] == 1 and report['builtin_release'] == pin(default), report)
        verify_copy(rolled, f1_source)
        old_host = target('rollback', default)
        with old_host.running():
            check(old_host.put(key, 'original', 'test') == fact, 'old binary lost receipt')

        provider = 'example.transition'
        external = 'example.lookup'
        old = build(root / 'prior', 'wrap', provider)
        latest = build(root / 'new', 'lower', provider)
        query = build(root / 'reader', 'lookup', external)
        upgrade = dict(action='upgrade', operation_id='switch', plugin_id=provider,
                       from_release=old['release'], release=latest['release'], expected_revision='2')
        rollback = dict(action='rollback', plugin_id=provider, upgrade_operation_id='switch',
                        from_release=latest['release'], release=old['release'], expected_revision='3')
        with app.running('--processors'):
            backup(app, root / 'online', error='NOT_READY')
            check(not (root / 'online').exists(), 'online backup wrote files')
            check(app.put(key, 'original', 'test') == fact, 'upgrade lost receipt')
            for package in [old, query, latest]:
                app.apply(**package)
            app.apply(action='activate', plugin_id=provider, release=old['release'], expected_revision='1')
            app.apply(action='configure', plugin_id=external, config={'value': 'original'}, expected_revision='1')
            app.apply(action='grant', plugin_id=external, expected_revision='1', grants=[dict(
                query_id='example.transform.get', contract_version='1.0.0', scope_policy_id='target', scope_params={})])
            app.apply(action='grant', plugin_id=external, expected_revision='2', grants=[])
            app.apply(action='bind', mode='pipeline', providers=[provider, 'builtin.ascii'], expected_revision='1')
            prefix = app.window()
            check(app.put(prefix + secrets.token_hex(16), 'A', 'a')['text'] == '[A]', 'old behavior')
            app.apply(**dict(upgrade, operation_id='wrong', from_release=query['release']), error='CONFLICT')
            switched = app.apply(**upgrade)
            check(app.apply(**upgrade) == switched and switched['target']['release'] == latest['release'], switched)
            app.apply(**dict(rollback, upgrade_operation_id=query['operation_id']), error='CONFLICT')
            check(app.put(prefix + secrets.token_hex(16), 'B', 'B')['text'] == 'B', 'new behavior')
            state = app.call('plugin', 'status')
        source = identities(app)
        bundle = root / 'checkpoint'
        root_files = Path(str(app.db) + '.plugins')
        (root_files / '.stage-unregistered').mkdir()
        old_wasm = root_files / old['release'][7:] / 'processor.wasm'
        aside = old_wasm.with_name('aside')
        old_wasm.rename(aside)
        backup(app, root / 'incomplete', error='DEPENDENCY_BLOCKED')
        check(not (root / 'incomplete/manifest.json').exists(), 'incomplete set was published')
        aside.rename(old_wasm)
        digest = backup(app, bundle)['manifest_pin']
        check(digest == pin(bundle / 'manifest.json') and identities(app) == source, 'source or pin changed')
        m = json.loads((bundle / 'manifest.json').read_bytes())
        index = m['processors']
        check(m['version'] == 'fons-backup/v2' and len(index['artifacts']) == 3 and
              index['records'] == '3' and index['receipts'] == '3' and
              {a['required_by'] for a in index['artifacts']} == {'enabled', 'disabled', 'retained'}, m)
        artifacts = bundle / 'artifacts'
        check(sorted(p.name for p in artifacts.iterdir()) == sorted(
            x['release'][7:] for x in [old, query, latest]), 'orphan included')
        member = artifacts / old['release'][7:] / 'processor.wasm'
        exact = member.read_bytes()
        member.write_bytes(exact[:-1])
        failed = target('failed')
        restore(failed, bundle, 'restore', digest, error='DEPENDENCY_BLOCKED')
        assert_unpublished(failed)
        member.write_bytes(exact)
        copy = target('restored')
        report = restore(copy, bundle, 'restore', digest)
        check(report['artifacts'] == 3 and report['host_epoch'] == identities(copy)[2], report)
        verify_copy(copy, source)
        check(copy.sql('SELECT count(*) FROM plugin_observations') == [(0,)], 'restored volatile plugin')
        for table in ('plugin_releases', 'plugin_activations', 'plugin_configs', 'capability_grants',
                      'extension_bindings', 'extension_binding_members', 'fons_command_receipts',
                      'example_transform_records', 'runtime_operations'):
            check(app.sql('SELECT * FROM ' + table + ' ORDER BY rowid') ==
                  copy.sql('SELECT * FROM ' + table + ' ORDER BY rowid'), 'copy differs in ' + table)
        with copy.running('--processors'):
            current = copy.call('plugin', 'status')
            check(current['plugins'] == state['plugins'] and current['binding'] == state['binding'], 'lost state')
            check(current['observations'][provider]['generation'] != state['observations'][provider]['generation'],
                  'reused generation')
            check(copy.put(key, 'original', 'test') == fact, 'restore lost receipt')
            copy.put(prefix + secrets.token_hex(16), 'unused', 'expired', error='CONFLICT')
            copy.apply(**dict(rollback, expected_revision='2'), error='CONFLICT')
            rollback['operation_id'] = 'reverse'
            restored = copy.apply(**rollback)
            check(copy.apply(**rollback) == restored, 'rollback replay')
            check(copy.call('plugin', 'status')['plugins'][provider]['revision'] == '4', 'revision rolled back')
            check(copy.put(copy.window() + secrets.token_hex(16), 'C', 'c')['text'] == '[C]', 'rollback failed')
        check(identities(app) == source and pin(bundle / 'manifest.json') == digest, 'copy mutated input')
        result = dict(source_schema=1, target_schema=2, old_host_rollback=True, switched_after_restore=True,
                      registered=3, copied=3, included_orphans=0, records=3, receipts=3,
                      cases=['offline exclusion', 'WAL-aware F1 upgrade', 'old binary rollback', 'source and manifest pins',
                             'historical artifact required', 'orphan exclusion', 'tamper before destination',
                             'fresh authority', 'revoked grant and configuration', 'retained receipts',
                             'selection CAS and operation replay', 'durable rollback after restore'])
        if previous:
            legacy = new('legacy', previous)
            with legacy.running('--processors'):
                legacy.apply(**old)
                legacy.apply(action='activate', plugin_id=provider, release=old['release'], expected_revision='1')
                legacy.apply(action='bind', mode='single', providers=[provider], expected_revision='1')
                legacy_key = legacy.window() + secrets.token_hex(16)
                legacy_record = legacy.put(legacy_key, 'before', 'prior')
                check(legacy_record['text'] == '[prior]', 'wrong source processor')
            old_bundle = root / 'older'
            source = identities(legacy)
            tool = target('legacy')
            backup(tool, root / 'implicit', error='UNSUPPORTED_VERSION')
            prior_pin = backup(tool, old_bundle, '--from-release', pin(previous))['manifest_pin']
            for verb, flag, exe in [('upgrade', '--from-release', binary), ('rollback', '--to-release', previous)]:
                name = 'legacy-' + verb
                report = restore(target(name), old_bundle, verb, prior_pin, flag, pin(previous))
                check(report['builtin_release'] == pin(exe) and report['artifacts'] == 1, report)
                host = target(name, exe)
                verify_copy(host, source)
                check(host.sql('SELECT count(*) FROM plugin_observations') == [(0,)], 'carried stale observation')
                with host.running('--processors'):
                    check(host.put(legacy_key, 'before', 'prior') == legacy_record, 'lost earlier F2a receipt')
                    check(host.put(host.window() + secrets.token_hex(16), 'A', 'a')['text'] == '[a]', report)
                check(host.sql('SELECT count(*) FROM example_transform_records') == [(2,)] and
                      host.sql('SELECT count(*) FROM fons_command_receipts') == [(2,)], 'legacy effects repeated')
            check(identities(legacy) == source and pin(old_bundle / 'manifest.json') == prior_pin and
                  legacy.sql('SELECT count(*) FROM fons_command_receipts') == [(1,)], 'legacy input mutated')
            result.update(previous_binary=pin(previous), legacy_f2a_upgrade_and_rollback=True,
                          legacy_f2a_receipt_replayed=True)
            result['cases'].extend(['old F2a host upgrade and rollback', 'previous F2a receipt replay'])
        return result
