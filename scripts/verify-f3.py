"""Native F3 workspace exercises. Requires the matching successful F2 run."""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import re
import runpy
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time

import jsonschema

# Keep the F2 source inventory and Go test-event parser identical for both runs.
f2 = runpy.run_path(str(Path(__file__).with_name('verify-f2.py')))
ROOT = f2['ROOT']
read, save, sha, check, output, utc = (f2[k] for k in ('read','save','sha','check','output','utc'))
F3 = ROOT / 'tests/f3/budget.json'
STORAGE = runpy.run_path(str(ROOT / 'scripts/ci_workspace_storage.py'))
SCHEMA = ROOT / 'docs/contracts/backup-v1.schema.json'
API_LOCK = ROOT / 'tests/f4/go-preview.json'
TAGS = 'fons_web,fons_data,fons_recovery'
SDK_CASES = {
    'TestBeforeOpen', 'TestPartialStartAndDrain', 'TestSharedUncertainCommit', 'TestDrainRetainedProvider',
    'TestPublicScopeBudget', 'TestRequiredWorkerFailure', 'TestWorkerStartupFailure',
    'TestPartialOwnerLedger', 'TestWebUpgradePreflight', 'TestWebWorkerFailure',
}
COMMON = {
    'TestRecordPublication','TestInterruptedPublisher',
    'TestEventTurnFairness','TestPublisherSaturation','TestOrderedWriteAdmission','TestRecordPublisherBudget','TestConcurrentRecordReplay','TestOperationIsolation','TestIndependentBackupPin','TestRecoveryStorageErrors','TestRecoverySessionLoss','TestPublicationReadback',
    'TestFirstReceiptPlans','TestOptionalReceiptStatistics',
    'TestKeeperProbePlan','TestQueuedOwnershipChecks','TestCheckAfterInFlightProbe','TestTransactionsAndInventory',
    'TestConcurrentInboxCreation','TestPublishAfterSubscriptionWait','TestRepositoryDialectScope','TestRepositoryParameters',
    'TestOrderedDeliveryPlans','TestDeliverySequenceHole','TestRecoveryPublication',
    'TestEventAllocation','TestTaskWorkerProbe','TestDeliveryWorkerProbe','TestWorkerTransactions',
    'TestSQLiteMigrationCut','TestPostgresMigrationCut','TestPostgresOwnerCheckpoint',
    'TestRecoveryHostProfile','TestDeploymentCopy','TestEventHandoff','TestEventHandoffCrash','TestWorkerTurn','TestDeliveryConfirmation',
    'TestMaintenanceSQLite','TestMaintenancePostgres','TestRecoveryDatabasePath','TestRecoveryManifestFailures','TestRecoveryWebBindings',
    'TestRecoveryWebInventory','TestRecoveryRunningTask','TestRecoveryExternal',
    'TestInterruptedRecovery','TestRecoveryReceiptHistory','TestOwnerPurge','TestPurgeDependencies','TestJointRecoverySQL','TestRecoveryHistoricalRetirement',
    'TestNativeRequestClock','TestStopBarrier','TestStopPrimaryLoss','TestStopLateReadDeadline','TestNativeAdmissionRecovery','TestBoundedApplicationPlans'
}
REDIS = {'TestRecoveryFactIsolation','TestJointRecoveryRedis','TestRedisMaintenance',
         'TestFactSnapshotEscapedBoundary','TestCacheReconnect','TestCacheAccess','TestCacheProbeScope','TestDisplayFallback'}


def cases(windows, *, grouped=True, reconciliation=True, pressure=True, stalled=True, backend_exit=True,
          cycle_evidence=True, statement_deadlines=True):
    tests = COMMON | ({'TestNativeSCM','TestRecoveryFileSharing'} if windows else REDIS)
    if not windows:
        tests.add('TestStalledPublication')
    if grouped:
        tests.update({'TestWriteGroupBarrier', 'TestWriteGroupBackpressure', 'TestWriteGroupIndependence',
                      'TestGroupSavepoints',
                      'TestLostGroupCommit', 'TestOperationReadSnapshot'})
    if grouped and reconciliation:
        tests.add('TestGroupReconciliation')
    if grouped and pressure:
        tests.update({'TestWriteGroupPressure', 'TestCommitPressure'})
    if backend_exit:
        tests.add('TestRecoveryBackendExit')
    if cycle_evidence:
        tests.add('TestCycleFailureEvidence')
    if statement_deadlines:
        tests.update({'TestPrecommitDeadline', 'TestExpiredStatementRollback', 'TestProbeCapacity',
                      'TestApplicationPoolReturn'})
    required = tests.copy()
    if statement_deadlines:
        required.update('TestApplicationPoolReturn/'+k for k in ('closed', 'transaction'))
    if backend_exit:
        required.update('TestRecoveryBackendExit/'+k for k in ('primary', 'extra', 'persistent', 'other', 'arrival', 'cancel'))
    if grouped and pressure:
        required.update('TestWriteGroupPressure/'+k for k in ('fast', 'slow', 'full'))
        if stalled:
            required.update('TestWriteGroupPressure/'+k for k in ('stalled', 'stalled-full', 'oversized'))
    if grouped and reconciliation:
        required.update('TestGroupReconciliation/'+k for k in ('rollback', 'commit'))
        if stalled:
            required.update('TestGroupReconciliation/stalled-'+k for k in ('rollback', 'commit'))
    if grouped:
        required.update('TestWriteGroupBarrier/'+k for k in ('confirmed', 'unknown', 'lost'))
    required.add('TestConcurrentRecordReplay/sqlite-attached')
    required.update({'TestInterruptedPublisher/cancel', 'TestInterruptedPublisher/disconnect'})
    for name in ('TestRecordPublication', 'TestConcurrentRecordReplay','TestOrderedDeliveryPlans','TestDeliverySequenceHole','TestRecoveryPublication',
                 'TestConcurrentInboxCreation','TestEventAllocation','TestTaskWorkerProbe','TestDeliveryWorkerProbe','TestWorkerTransactions',
                 'TestEventHandoff','TestEventHandoffCrash','TestWorkerTurn','TestDeliveryConfirmation',
                 'TestRecoveryWebInventory','TestRecoveryRunningTask','TestRecoveryExternal',
                 'TestOwnerPurge','TestRecoveryReceiptHistory','TestJointRecoverySQL','TestRecoveryHistoricalRetirement','TestStopBarrier',
                 *([] if windows else ['TestJointRecoveryRedis'])):
        required.update(f'{name}/{driver}' for driver in ('sqlite','postgres'))
    required.update(f'TestRecoveryReceiptHistory/{db}/{kind}' for db in ('sqlite','postgres')
                    for kind in ('target','result','duplicate','version','retention','generation','timestamp','digest'))
    required.update(f'TestRecoveryWebBindings/{db}/{kind}' for db in ('sqlite','postgres')
                    for kind in ('missing','extra','provider','disabled'))
    required.update(f'TestPurgeDependencies/{db}/{kind}' for db in ('sqlite','postgres')
                    for kind in ('control','reference','configuration','selection','task','schedule'))
    required.update('TestPostgresOwnerCheckpoint/'+n for n in ('before','after','different','invalid'))
    required.update('TestOrderedWriteAdmission/'+n for n in ('cancel','rebind','pending','blocked','stopped','resume'))
    required.update('TestIndependentBackupPin/'+n for n in ('occupied','source','bundle','changed','extra'))
    required.update('TestRecoverySessionLoss/'+n for n in ('snapshot','staged','partial','committed','readback'))
    required.update('TestRecoveryDatabasePath/'+n for n in ('identity','backup-links','check-restore-links'))
    if not windows:
        required.update('TestRecoveryDatabasePath/'+n for n in
                        ('backup-alias','check-restore-alias','before-manifest','commit/primary','before-bootstrap'))
    required.update('TestPublicationReadback/'+n for n in
                    ('workspace.aes','recovery.intent','recovery.json','recovery.aes','unexpected'))
    required.update('TestOptionalReceiptStatistics/'+n for n in ('busy','lost'))
    required.update('TestKeeperProbePlan/'+n for n in ('0','1','512'))
    required.update('TestBoundedApplicationPlans/'+n for n in ('512','4','0'))
    required.update('TestRecoveryHostProfile/'+n for n in ('web','data','both','missing-web',
                    'missing-data','wrong-os','wrong-tag','missing-features','foreground','other-command'))
    for phase in ('snapshot/primary','snapshot/extra','before-manifest','stage/primary',
                  'stage/extra','rotated','commit/extra','commit/primary','before-bootstrap',
                  'manifest-published','bootstrap-published'):
        required.add('TestInterruptedRecovery/'+phase)
    if windows:
        required.update('TestRecoveryFileSharing/'+n for n in
                        ('workspace.json','recovery.intent','recovery.json','recovery.aes'))
    else:
        required.add('TestRecoveryFactIsolation/published-restart')
        required.update('TestCacheReconnect/'+n for n in ('restart','grow'))
        required.update('TestDisplayFallback/'+n for n in ('sqlite','postgres'))
        required.update('TestStalledPublication/'+n for n in ('sqlite','postgres'))
    for layer in ('host','source'):
        required.update(f'TestNativeAdmissionRecovery/{layer}-{i}' for i in range(1,4))
    return '^('+'|'.join(sorted(tests))+')$', required


HTTP_RESTART_PROFILES = ('web', 'sqlite', 'postgres')
HTTP_RESTART_TESTS = {'TestNativeHTTPRestart/' + name for name in HTTP_RESTART_PROFILES}
HTTP_RESTART_ARGS = ['test', '-p', '1', '-json', '-count=1', '-tags', TAGS, '-race',
                     '-run', '^TestNativeHTTPRestart$', '-timeout=5m', './tests/f2']


def check_peer(report, parent, inputs):
    runs = [c for c in report['commands'] if c['name'] == 'peer']
    if report['system'] != 'linux' or report['mode'] != 'standard':
        check('peer' not in report and not runs, 'unexpected peer scope')
        return
    phases = ['both', 'disabled', 'killed', 'recovery', 'resumed', 'stopped']
    hashes = {'fons': parent['binaries']['default']['sha256'],
              'native.py': inputs['tests/f2a/native.py'], 'peer.py': inputs['tests/f3/peer.py']}
    trials = [dict(interrupted=side, peer_phases=phases, peer_receipts=live, recovered_receipts=other,
                   foreign_rejections=2, peer_restarted=True)
              for side, live, other in [('left', 6, 2), ('right', 8, 8)]]
    expected = dict(schema='fons.peer-client/v1', sha256=hashes, trials=trials)
    raw = json.dumps(expected, sort_keys=True) + '\n'
    check(json.dumps(report.get('peer'), sort_keys=True) + '\n' == raw
          and len(runs) == 1 and runs[0]['cwd'] == 'client' and runs[0]['exit_code'] == 0
          and runs[0]['argv'][1:] == ['-I', '-B', 'peer.py']
          and runs[0]['sha256'] == hashlib.sha256(raw.encode()).hexdigest(), 'independent peer')


def check_http_restart(report, parent):
    """Review the Linux interruption run separately from graceful stop and timing."""
    commands = [c for c in report['commands'] if c['name'] == 'http-restart']
    if report['system'] != 'linux' or report['mode'] != 'standard':
        check('http_restart' not in report and not commands, 'unexpected interruption scope')
        return
    result = report.get('http_restart', {})
    programs = {k: parent['binaries'][k]['sha256'] for k in ('web', 'full')}
    check(result.get('programs') == programs, 'interruption executables')
    tests = result['tests']
    expected = sorted(HTTP_RESTART_TESTS | {'TestNativeHTTPRestart'})
    check(tests['required'] == sorted(HTTP_RESTART_TESTS) and tests['skipped'] == []
          and tests['passed'] == expected and tests['passed_including_subtests'] == len(expected),
          'HTTP restart cases')
    check(len(commands) == 1 and commands[0]['argv'] == ['go', *HTTP_RESTART_ARGS]
          and re.fullmatch('[a-f0-9]{64}', commands[0]['sha256'])
          and commands[0]['exit_code'] == 0 and commands[0]['cwd'] == 'candidate',
          'HTTP restart command')
    check(set(result['profiles']) == set(HTTP_RESTART_PROFILES), 'HTTP restart profiles')
    limits = read(ROOT / 'tests/f2/budget.json')['smoke']
    for profile, row in result['profiles'].items():
        check(row['profile'] == profile and row['data'] is (profile != 'web')
              and len(row['rounds']) == 3 and type(row['shutdown_ms']) is int
              and 0 <= row['shutdown_ms'] <= limits['shutdown_ms'],
              'HTTP restart configuration')
        total = 1
        for r, cut in zip(row['rounds'], (1, 8, 16), strict=True):
            check(all(type(r[k]) is int for k in ('cut','success_headers','prior','committed','retried','final'))
                  and r['cut'] == cut and cut <= r['success_headers'] <= r['committed'] <= 31
                  and r['prior'] == total and r['retried'] == 32 - r['committed']
                  and r['final'] == total + 32, 'HTTP reconciliation counts')
            total += 32
            effects = None if profile == 'web' else dict(
                acknowledged=str(total), events=str(total), tasks='1', fact_revision='1')
            check(r.get('effects') == effects, 'effects after HTTP restart')
        check(type(row['records']) is int and row['records'] == limits['initial_records'] + total,
              'HTTP restart record count')


def check_group_reconciliation(observations, *, stalled=True):
    groups = [(v['test'], v['result']) for v in observations if v['result'].startswith('A10 group ')]
    expected = [
        ('TestGroupReconciliation/rollback', 'A10 group attempted=4 found=0 reconciled=33'),
        ('TestGroupReconciliation/commit', 'A10 group attempted=4 found=4 reconciled=33'),
    ]
    if stalled:
        expected.extend([
            ('TestGroupReconciliation/stalled-rollback', 'A10 group attempted=6 found=0 reconciled=33'),
            ('TestGroupReconciliation/stalled-commit', 'A10 group attempted=6 found=6 reconciled=33'),
        ])
    check(groups == expected, 'group reconciliation after restart')


def check_stalled_publication(observations, windows, *, grouped=True, stalled=True):
    rows = [(v['test'],v['result']) for v in observations if v['result'].startswith('A12 stall ')]
    check(len(rows) == (0 if windows else 2), 'stalled publisher coverage')
    commits = [(v['test'], v['result']) for v in observations if v['result'].startswith('A12 commits ')]
    check(len(commits) == (2 if grouped and not windows else 0), 'transaction count coverage')
    if windows:
        return
    for db in ('sqlite','postgres'):
        pattern = (rf'A12 stall driver={db} publishing=2 queued=32 rejected=2 canceled=16 '
                   r'refilled=16 resumed=34 final=36 reads_us=([0-9]+) held_us=([0-9]+)')
        check(any(test == 'TestStalledPublication/'+db and (m:=re.fullmatch(pattern,line))
                  and 0 < int(m[1]) < int(m[2]) for test,line in rows), 'publisher isolation')
        if grouped:
            limit = 6 if stalled else 4
            counts = rf'A12 commits driver={db} records=34 physical=([0-9]+) largest=([2-{limit}])'
            # The two writers already held at the barrier each commit alone.
            check(any(test == 'TestStalledPublication/'+db and (m:=re.fullmatch(counts,line))
                      and (int(m[1])-2)*int(m[2]) >= 32 and int(m[1])+int(m[2]) <= 35
                      for test,line in commits), 'unexpected physical transaction count')


def check_cache_observations(observations, windows):
    rows = [(v['test'],v['result']) for v in observations if v['result'].startswith(('A09 cache ','A09 display '))]
    check(len(rows) == (0 if windows else 4), 'cache recovery coverage')
    if windows:
        return
    for mode in ('restart','grow'):
        check(('TestCacheReconnect/'+mode, f'A09 cache link={mode} read_blocked=true write_blocked=true loads=0 fact_keys=0')
              in rows, 'cache role verification')
    for db in ('sqlite','postgres'):
        pattern = rf'A09 display driver={db} first_us=([0-9]+) later_us=\[([0-9]+) ([0-9]+) ([0-9]+)\] backoff=true control_us=[0-9]+'
        check(any(test == 'TestDisplayFallback/'+db and (m:=re.fullmatch(pattern,line))
                  and all(int(x)>0 for x in m.groups()) and sum(map(int,m.groups()[1:])) < 1000000
                  for test,line in rows), 'authoritative display fallback')


def maintenance_evidence(log, required, windows):
    result=f2['require_tests'](log,required)
    messages=[]
    for line in log.read_text(encoding='utf-8').splitlines():
        event=json.loads(line)
        if event['Action']!='output' or 'Test' not in event:
            continue
        body=event['Output'].strip().partition('.go:')[2].partition(': ')[2]
        if body.startswith(('A10 group ','A12 stall ','A12 commits ','A09 cache ','A09 display ','A11 publication ','A11 reply ','A11 session ','receipt force_','delivery force_','A12 clock ','A10 allocation ','A10 interrupted ','A12 idle ','A10 handoff ','A11-01 ','A11-02 ','A11-03 ','A11-04 ','A12-02 ','WAL snapshot ',
                            'PostgreSQL snapshot ','primary=')):
            messages.append(body)
            result['observations'].append(dict(test=event['Test'],time=event['Time'],result=body))
    for prefix,count in [('A11 publication ',2),('A11 reply ',2),('A11 session ',5),('receipt force_',2),('delivery force_',4),('A12 clock ',1),('A10 allocation ',2),('A10 interrupted ',2),('A12 idle ',2),('A10 handoff ',6),('A11-01 ',6),('A11-02 ',2),('A11-03 ',3),('A11-04 ',6),('A12-02 ',3),
                         ('WAL snapshot ',1),('PostgreSQL snapshot ',1),('primary=',2 if windows else 4)]:
        check(sum(m.startswith(prefix) for m in messages)==count, 'missing observations '+prefix)
    check_cache_observations(result['observations'],windows)
    check_stalled_publication(result['observations'],windows)
    check_group_reconciliation(result['observations'])
    return result


def check_queue(samples, q):
    check(len(samples) == 2*q['repetitions'], 'pressure repetitions')
    for layer in ('source','host'):
        active, queued = q[layer]
        rows = [s for s in samples if s['layer']==layer]
        check([s['run'] for s in rows]==list(range(1,q['repetitions']+1)),layer)
        for r in rows:
            check((r['peak_active'],r['peak_queued'])==(active,queued) and
                  r['rejected']==2*q['excess'] and r['cancelled']==r['refilled']==queued//2 and
                  r['remaining']==0 and 0<=r['reclaim_us']<=1000*q['reclaim_ms'] and
                  r['elapsed_us']<=1000*q['finish_ms'], 'queue bounds')


def check_stop(stop, windows):
    if windows:
        check(stop['controller']=='SCM' and stop['passed'] and stop['account']=='LocalService'
              and not stop['overlap'] and stop['busy_sqlite'] and
              stop['service_owned'] and stop['other_account_denied'] and
              stop['pinned_shell'] and stop['incomplete_http_request'] and
              stop['listener_released'] and stop['lock_released'] and
              stop['event_effects']==stop['task_effects']==1 and
              len(stop['stops_ms'])==2 and max(stop['stops_ms'])<=5000,'SCM stop')
    else:
        check(stop['signal']=='SIGTERM' and stop['elapsed_ms']<=5000 and
              stop['blocked_sessions']>=2 and stop['revision_on_restart']=='1' and
              stop['revision_after_replay']=='2' and stop['task_effects']=='1' and
              stop['incomplete_control_frame'] and stop['incomplete_http_request'],'signal stop')


def check_service(out, stop, binaries, shell, validator):
    path = out / 'manifest-service.json'
    manifest = read(path)
    validator.validate(manifest)
    pin = 'sha256:' + binaries['service']['sha256']
    check(stop['service_manifest'] == 'sha256:' + sha(path) and
          stop['foreground_mismatch_denied'] and stop['private_copies_removed'] and
          stop['recovered_revision'] == 1 and manifest['state'] == 'complete' and
          manifest['framework_release']['digest'] == manifest['application_release']['digest'] == pin and
          binaries['service']['sha256'] != binaries['full']['sha256'] and
          [r['driver'] for r in manifest['sources']] == ['sqlite'] and
          [(a['plugin_id'],a['release_digest']) for a in manifest['artifacts']] == [('@runtime',shell)],
          'service recovery identity')


def check_upgrade(r, out, driver, windows, binaries, validator, *, rotation=True):
    if rotation:
        keys = r['key_recovery']
        check(keys['versions'] == ['test.v1', 'test.v2']
              and keys['offline_refusals'] == ['key', 'authentication', 'key', 'authentication', 'key-version']
              and keys['old_key_restore_blocked'] is True and keys['matched_receipts'] == keys['reopened_revision'] == 2
              and type(keys['stop_ms']) is int and 0 <= keys['stop_ms'] <= 5000, 'versioned key restore')
    check(r['passed'] and r['independent_pin'] and r['checked_publication'] and r['used_copy_blocked'] and
          r['old_binary_blocked'] and r['old_command_blocked'] and
          r['rollback_revision']==1 and r['isolated_revision']==2 and r['primary']==driver and
          r['reauthorization_required'] and r['redis']==(not windows) and r['postgres_source'] and
          r['unavailable_facts_checked'] is (not windows) and r['quiet_cache_fallback'] is (not windows) and
          r['releases']==len(r['stop_ms'])==3 and max(r['stop_ms'])<=5000, 'native rollback')
    for op,key,binary,version in [('original','manifest_v1','previous','workspace/v1'),
                                  ('updated','manifest_v2','full','workspace/v2')]:
        path=out/f'manifest-{driver}-{op}.json'
        m=read(path)
        validator.validate(m)
        check('sha256:'+sha(path)==r[key] and m['application_release']['version']==version and
              m['application_release']['digest']=='sha256:'+binaries[binary]['sha256'] and
              len(m['artifacts'])==3 and len(m['keys'])==1 and m['state']=='complete' and
              [s['driver'] for s in m['sources']]==[driver,'postgres']+([] if windows else ['redis','redis']),
              'manifest identity')
        if rotation:
            version_id = 'test.v1' if op == 'original' else 'test.v2'
            check(m['keys'] == [dict(key_id=version_id, algorithm_version='aes-256-gcm/v1',
                                    recovery_ref='env:FONS_RECOVERY_KEY')], 'recovery key version')
        if op=='original':
            old=m['ownership']
        else:
            check(m['ownership']['host_epoch']!=old['host_epoch'] and
                  m['ownership']['owner_lineage']!=old['owner_lineage'],'ownership reused')
    return r


def check_slopes(samples, rates):
    # Recompute against elapsed time with centered values, independently of Go.
    x = [s['elapsed_ms'] / 60000 for s in samples]
    check(len(x) >= 3 and all(a < b for a,b in zip(x, x[1:])), 'sample times')
    mean = math.fsum(x) / len(x)
    xx = math.fsum((v-mean)**2 for v in x)
    for counter in ('rss_bytes', 'disk_bytes', 'handles', 'goroutines'):
        y = [s[counter] for s in samples]
        avg = math.fsum(y) / len(y)
        rate = math.fsum((a-mean)*(b-avg) for a,b in zip(x,y)) / xx
        if counter.endswith('_bytes'):
            rate /= 1 << 20
        observed = rates[counter.replace('_bytes','_mib')]
        check(math.isclose(rate, observed, rel_tol=1e-9, abs_tol=1e-9), 'growth mismatch '+counter)


def check_life(r, name, budget, extended, windows):
    l,load=budget['lifecycle'],budget['load']
    duration=l['extended_linux_phase_seconds'] if extended else l['active_seconds']
    check(r['passed'] is True and {'violation', 'load_outcomes', 'cycle_snapshot'}.isdisjoint(r) and
          r['profile']==name and r['budget_digest']=='sha256:'+sha(F3) and
          r['active_seconds']==r['idle_seconds']==duration and r['redis']==(not windows),
          'lifecycle identity')
    check(r['cycles']>=duration*1000/l['cycle_ms']*l['minimum_cycles_fraction'] and
          r['initial_drain_ms']<=l['backlog_deadline_seconds']*1000,'lifecycle progress')
    clock=r.get('request_clock',{})
    check(clock.get('source')==('QueryPerformanceCounter' if windows else 'time.Since')
          and type(clock.get('ticks_per_second')) is int and clock['ticks_per_second']>1000
          and (windows or clock['ticks_per_second']==1_000_000_000), 'request clock')
    # Each row is one complete eight-client tick. Batch percentiles use
    # nearest rank, including when p95 and p99 both select the maximum.
    groups,writes=r['cycle_us'],l['writes_per_cycle']
    check(type(r['cycles']) is int and type(groups) is list and
          len(groups)==r['cycles']<=duration*1000//l['cycle_ms'], 'cycle count')
    for k,row in enumerate(groups,1):
        check(type(row) is list and len(row)==writes and
              all(type(x) is int and x>0 for x in row) and row==sorted(row) and
              all(row[(p*writes-1)//100]<=1000*load[f'p{p}_ms'] for p in (95,99)),
              f'cycle {k} latency')
    check(r['seed']['requests']==load['initial_records'] and r['seed']['errors']==0 and
          r['rejected_bytes']==load['rejected_bytes'],'seed or rejection')
    expected=[(n,i) for n in load['concurrency'] for i in range(1,load['repetitions']+1)]
    check(len(r['load'])==len(expected),'missing latency measurements')
    for (n,i),row in zip(expected,r['load']):
        check(row['name']==f'c{n}-r{i}' and row['concurrency']==n and
              row['requests']==load['measured_per_level'] and row['errors']==0 and
              row['error_rate']==0 and row['throughput_rps']>0 and
              0<row['p50_ms']<=row['p95_ms']<=row['p99_ms']<=load['p99_ms'] and
              row['p95_ms']<=load['p95_ms'], 'latency or correctness')
    total=load['initial_records']+len(expected)*(load['warmup_per_level']+load['measured_per_level'])
    total+=r['cycles']*l['writes_per_cycle']+1
    before,after=r['before_cleanup'],r['after_cleanup']
    check(before['events']==before['receipts']==before['records']==after['records']==total and
          after['events']==after['receipts']==after['tasks']==1 and
          before['tasks']==r['cycles']+1 and after['retired_events']==total-1 and
          after['retired_tasks']==r['cycles'] and after['elapsed_ms']<=1000*l['max_reclaim_seconds'],
          'cleanup')
    check(r['verified']==dict(active=0,events=total,floor=total,receipts=1,records=total,
          releases=3,retained_tasks=1,tasks=r['cycles']+1),'recovery totals')
    check(r['shutdown']['ms']<=l['drain_ms'] and all(r['shutdown'][k]==0 for k in
          ['workers','sessions','streams']), 'shutdown')
    for phase in ['active','idle']:
        samples=r[phase]
        check(len(samples)>=duration//l['sample_seconds']+1 and samples[-1]['elapsed_ms']>=duration*1000,
              'incomplete resource sampling')
        check_slopes(samples, r[phase+'_growth_per_minute'])
        for entry in samples:
            check(0<entry['rss_bytes']<=entry['peak_rss_bytes']<=l['peak_rss_mib']<<20 and
                  0<entry['handles']<=l['peak_handles'] and 0<entry['goroutines']<=l['peak_goroutines'] and
                  entry['workers']==2 and 0<=entry['max_pg_connections']<=l['max_pg_connections_per_database'] and
                  entry['disk_bytes']-r['initial']['disk_bytes']<=l['max_disk_growth_mib']<<20,
                  'resource budget')
    for counter in ('goroutines','handles'):
        check(r['idle'][-1][counter]-r['idle'][0][counter]<=l[f'idle_extra_{counter}'],'idle endpoint')
    for metric in ('rss_mib','disk_mib','handles','goroutines'):
        check(r['idle_growth_per_minute'][metric]<=l[f'max_idle_{metric}_per_minute'],'idle growth')
    return r



def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--windows',action='store_true',help='Windows Server 2022, including a temporary SCM service')
    parser.add_argument('--runner-data',action='store_true',help='Windows lifecycle on the separate NTFS runner volume')
    parser.add_argument('--extended',action='store_true',help='extended Linux lifecycle, repeat both profiles')
    parser.add_argument('--go',default=os.environ.get('FONS_GO','go'))
    parser.add_argument('--f2',type=Path,required=True,help='successful F2 output on this checkout and machine')
    parser.add_argument('--out',type=Path,required=True)
    args=parser.parse_args()
    go=shutil.which(args.go)
    windows=args.windows
    if args.runner_data and not windows:
        parser.error('--runner-data requires native Windows')
    system='windows' if windows else 'linux'
    if not go or not os.getenv('FONS_TEST_PG') or (not windows and not os.getenv('FONS_TEST_REDIS_SERVER')):
        parser.error('Set Go and the same disposable service fixtures as F2')
    out=args.out.resolve()
    check(not out.is_relative_to(ROOT),'use a new report directory outside the checkout')
    out.mkdir(parents=True,exist_ok=False)
    env=os.environ.copy()
    for k in list(env):
        if k.startswith(('FONS_F3_', 'FONS_SOURCE_', 'FONS_RECOVERY_', 'FONS_TEST_RECOVERY_', 'FONS_TEST_P9_')) or k in ('FONS_PRIMARY','FONS_CACHE','FONS_FACTS'):
            del env[k]
    env.update(GOTMPDIR=tempfile.gettempdir(),GOMAXPROCS='4',GOTOOLCHAIN='local',FONS_F3_REPORT=str(out),FONS_WEB_BUILDS='1',
               FONS_F2_ACCEPT='1',PATH=str(Path(go).parent)+os.pathsep+env['PATH'])
    budget=read(F3)
    spec=budget['platform']
    report=dict(schema='fons.f3-report/v1',verdict='failed',started_at=utc(),system=system,
                mode='extended' if args.extended else 'standard',commit=output('git','rev-parse','HEAD'),
                previous=budget['previous'],budget_sha256=sha(F3),backup_contract_sha256=sha(SCHEMA),
                commands=[],binaries={},lifecycles={},gomaxprocs=4)
    f2dir=args.f2.resolve()

    def run(name,*cmd,cwd=ROOT,timeout=900,consumer=None,runtime=None):
        print(f'Running {name}',flush=True)
        if runtime is None:
            runtime = env
        if consumer is not None:
            cwd = consumer.cwd
            runtime = {k: v for k, v in consumer.env.items() if not k.startswith(('NOTEBOOK_', 'FONS_'))}
        log,errors=out/(name+'.log'),out/(name+'.stderr.log')
        began=time.monotonic()
        with log.open('wb') as stream,errors.open('wb') as stderr:
            result=subprocess.run(cmd,cwd=cwd,env=runtime,stdout=stream,stderr=stderr,timeout=timeout)
        args=[str(s) for s in cmd]
        args[0]=Path(args[0]).name
        if '-o' in args:
            pos=args.index('-o')+1
            args[pos]='<temporary>/'+Path(args[pos]).name
        location = 'candidate' if cwd==ROOT else ('client' if name=='peer' else 'previous')
        if consumer is not None:
            location = 'consumer'
        report['commands'].append(dict(name=name,argv=args,cwd=location,
            exit_code=result.returncode,seconds=round(time.monotonic()-began,3),
            sha256=sha(log),stderr_sha256=sha(errors)))
        if result.returncode:
            for p in (log,errors):
                print(p.read_text(encoding='utf-8',errors='replace')[-2800:],flush=True)
            raise RuntimeError(f'{name} failed')
        return log

    try:
        check(not output('git','status','--porcelain'),'clean committed checkout required')
        check(sys.platform==('win32' if windows else 'linux') and
              platform.machine().lower()==('amd64' if windows else 'x86_64'),'native amd64 required')
        if windows:
            check(not args.extended and sys.getwindowsversion().build==spec['windows']['build'],
                  'Windows Server 2022 standard profile required')
        go_version=subprocess.check_output([go,'version'],env=env,cwd=ROOT,text=True).strip()
        check(go_version==f"go version go{spec['go']} {system}/amd64",'native Go version')
        report['go']=go_version
        parent=read(f2dir/'report.json')
        sources=f2['source_index']()
        check(parent['verdict']=='passed' and parent['commit']==report['commit'] and
              parent['system']==system and parent['go']==go_version and parent['gomaxprocs']==4 and
              parent['sources_sha256']==sha(f2dir/'sources.json') and read(f2dir/'sources.json')==sources,
              'run F2 on the same checkout first')
        f2['check_web_writer'](parent, windows, f2dir)
        if not windows:
            unit = parent['unit']
            required = set(unit['required'])
            logs = [c for c in parent['commands'] if c['name'] == 'unit']
            log = f2dir/'unit.log'
            check(len(logs) == 1 and logs[0]['exit_code'] == 0 and sha(log) == logs[0]['sha256'] and
                  f2['REDIS_LOG_TESTS'] <= required and f2['require_tests'](log, required) == unit,
                  'F2 Redis diagnostics and unit log')
        services=parent['services']
        check(services['postgres'].split()[0]==spec['postgres'] and
              (windows or 'v='+spec['redis_linux']+' ' in services['redis']),'service versions')
        report.update(services=services,arch=parent['arch'],os_release=parent['os_release'],
                      specifications=parent['specifications'],fixtures=parent['fixtures'],
                      dependency_locks={file:sources[file] for file in sources if
                                        file.endswith('/package-lock.json') or file in ('go.mod','go.sum')})
        report['f2_sha256']=sha(f2dir/'report.json')
        report['sources_sha256']=parent['sources_sha256']
        machine=json.loads(output('node','-e',
            'const os=require("node:os");console.log(JSON.stringify({cpu:os.cpus()[0].model,'
            'memory_bytes:os.totalmem(),parallelism:os.availableParallelism()}))'))
        check(machine['cpu']==parent['machine']['cpu'] and machine['parallelism']>=spec[system]['logical_minimum']
              and machine['memory_bytes']>=spec[system]['ram_minimum_mib']<<20,'machine requirements')
        report['machine']=machine
        for project,release in parent['artifacts'].items():
            check(read(ROOT/project/'dist/pin.json')['release']==release,'rebuild F2 artifacts')
        old=read(ROOT/'docs/evidence/f2/amd64-20261223'/f'{system}.json')
        check(old['commit']==report['previous'] and old['binaries']['default']==parent['binaries']['default'],
              'default binary or F2 baseline drift')
        report['binaries']['default']=parent['binaries']['default']
        check(output('git','rev-parse',report['previous']+'^{commit}')==report['previous'],'previous F2 commit missing')
        with tempfile.TemporaryDirectory(prefix='fons-f3-') as folder:
            temp=Path(folder)
            previous=temp/'source'
            archive=temp/'previous.tar'
            with archive.open('wb') as stream:
                subprocess.run(['git','archive','--format=tar',report['previous']],cwd=ROOT,
                               env=env,stdout=stream,check=True)
            with tarfile.open(archive) as data:
                data.extractall(previous,filter='data')
            for file in ('go.mod','go.sum'):
                check(sha(previous/file)==sha(ROOT/file),'dependency lock changed')
            products=[
                ('previous','PREVIOUS',previous,'fons_web,fons_data','fons-workspace'),
                ('full','HOST',ROOT,'fons_web,fons_data','fons-workspace'),
                ('recovery','TOOL',ROOT,TAGS,'fons-recovery')]
            if windows:
                products.append(('service','SERVICE',ROOT,'fons_web,fons_data,fons_service','fons-service'))
            for name,key,source,tags,command in products:
                dest=temp/(name+('.exe' if windows else ''))
                run('build-'+name,go,'build','-trimpath','-buildvcs=false','-ldflags=-s -w','-tags',tags,
                    '-o',dest,'./cmd/'+command,cwd=source)
                report['binaries'][name]=dict(bytes=dest.stat().st_size,sha256=sha(dest))
                env['FONS_F3_'+key]=str(dest)
            check(report['binaries']['previous']['sha256']==old['binaries']['full']['sha256'],
                  'previous native binary mismatch')
            check(report['binaries']['full']['sha256']==parent['binaries']['full']['sha256'],
                  'candidate binary mismatch')
            flags=['test','-p','1','-json','-count=1','-tags',TAGS]
            if not args.extended:
                run('vet',go,'vet','-tags',TAGS+',fons_service','./...')
                log = run('sdk-api', go, 'run', '-mod=readonly', './tests/f4/api')
                report['go_api_sha256'] = sha(API_LOCK)
                check(log.read_bytes() == ('Go preview API ' + report['go_api_sha256'] + '\n').encode(),
                      'public Go API lock')
                if windows:
                    # Run the same four application cases in the actual E01
                    # consumer, with no workspace or checkout replacement.
                    sys.path.insert(0, str(ROOT/'tests/f3'))
                    from notebook_build import Consumer
                    project = Consumer(temp/'app', report['commit'], report['commit'])
                    project.env['CGO_ENABLED'] = '1'  # match the Windows cross-build profile
                    check(project.go('version') == go_version, 'consumer Go toolchain')
                    for mode in ('headless', 'web'):
                        project.build(mode)
                    report['application_export'] = project.record
                    app={'TestIndependent'+case for case in ('Hosts','Ingress','Batch','Pressure')}
                    report['application_smoke']={}
                    for name, tests, target, consumer in (
                            ('assembly', SDK_CASES, './sdk/host', None),
                            ('notebook', app, '.', project)):
                        profile='^('+'|'.join(sorted(tests))+')$'
                        log=run(name,go,'test','-mod=readonly','-tags=fons_web',
                                '-json','-count=1','-run',profile,target,consumer=consumer)
                        report['application_smoke'][name]=f2['require_tests'](log,tests)
                    check(project.locks() == project.record['locks'], 'consumer test changed module locks')
                regex,required=cases(windows)
                native=run('maintenance',go,*flags,*([] if windows else ['-race']),'-run',regex,
                           '-timeout=12m','./internal/core','./internal/modules/events','./internal/modules/tasks','./internal/workspace','./internal/storage/redis','./internal/storage/sqlite','./internal/storage/postgres')
                report['maintenance']=maintenance_evidence(native,required,windows)
                report['pressure']=read(out/'pressure.json')
                check_queue(report['pressure'],budget['queue'])
                required={'TestNativeUpgrade/sqlite','TestNativeUpgrade/postgres'}
                if not windows:
                    required.add('TestNativeSignal')
                    client = temp/'client'
                    client.mkdir()
                    default = client/'fons'
                    run('build-default',go,'build','-trimpath','-buildvcs=false','-ldflags=-s -w',
                        '-o',default,'./cmd/fons')
                    check(sha(default)==parent['binaries']['default']['sha256'],'peer binary mismatch')
                    for file in ('tests/f2a/native.py','tests/f3/peer.py'):
                        shutil.copyfile(ROOT/file,client/Path(file).name)
                    report['peer'] = read(run('peer',sys.executable,'-I','-B','peer.py',cwd=client))
                    check_peer(report,parent,sources)
                    web = temp/'web'
                    run('build-web',go,'build','-trimpath','-buildvcs=false','-ldflags=-s -w',
                        '-tags',f2['PROFILES']['web'],'-o',web,'./cmd/fons-workspace')
                    programs = {'web':sha(web), 'full':report['binaries']['full']['sha256']}
                    check(programs['web']==parent['binaries']['web']['sha256'],'Web binary mismatch')
                    env.update(FONS_F2_REPORT=str(out),FONS_F2_WEB_BIN=str(web),FONS_F2_FULL_BIN=str(temp/'full'))
                    result = run('http-restart',go,*HTTP_RESTART_ARGS)
                    report['http_restart'] = {
                        'programs':programs,
                        'tests':f2['require_tests'](result,HTTP_RESTART_TESTS),
                        'profiles':{k:read(out/f'interrupted-{k}.json') for k in HTTP_RESTART_PROFILES}}
                    check_http_restart(report,parent)
                report['cli']=f2['require_tests'](run('upgrade',go,*flags,'-timeout=8m','./tests/f3'),required)
                stop=read(out/('scm.json' if windows else 'signal.json'))
                check_stop(stop,windows)
                report['shutdown']=stop
                validator=jsonschema.Draft202012Validator(read(SCHEMA),format_checker=jsonschema.FormatChecker())
                if windows:
                    check(stop.get('controller_busy_timeout_ms') == 1000, 'SCM controller lock budget')
                    check_service(out,stop,report['binaries'],parent['artifacts']['web'],validator)
                report['upgrade']={drv:check_upgrade(read(out/f'upgrade-{drv}.json'),out,drv,windows,
                                                     report['binaries'],validator)
                                   for drv in ('sqlite','postgres')}
            env['FONS_F3_LIFECYCLE']='1'
            env['FONS_F3_EXTENDED']='1' if args.extended else '0'
            with STORAGE['environments'](args.runner_data, env, report) as children:
                for driver in ('sqlite','postgres'):
                    # One process per profile keeps heap and high-water counters independent.
                    name=driver+('-extended' if args.extended else '')
                    result=run('lifecycle-'+name,go,*flags,'-timeout=85m' if args.extended else '-timeout=22m',
                               '-run',f'^TestNativeLifecycle$/^{driver}$','./internal/workspace',
                               timeout=5400 if args.extended else 1380, runtime=children[driver])
                    f2['require_tests'](result,{'TestNativeLifecycle/'+driver})
                    report['lifecycles'][name]=check_life(read(out/f'lifecycle-{name}.json'),name,
                                                          budget,args.extended,windows)
            check(sources==f2['source_index']() and not output('git','status','--porcelain'),'source changes during run')
        report['verdict']='passed'
    finally:
        report['finished_at']=utc()
        save(out/'report.json',report)
        print(f"F3 native {system} {report['verdict']} ({out})",flush=True)


if __name__=='__main__':
    main()
