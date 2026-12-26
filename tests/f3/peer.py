"""Linux F3 client. Run an exported copy next to native.py and the pinned fons."""
from contextlib import suppress
import hashlib
import json
import os
from pathlib import Path
import runpy
import secrets
import signal
import stat
import tempfile

HERE = Path(__file__).resolve().parent
CLIENT = runpy.run_path(str(HERE/'native.py'))
Host, check, command = (CLIENT[k] for k in ('Host', 'check', 'COMMAND'))


class Interrupt(Exception):
    """Leave the client scope through its forced child cleanup path."""


def inspect(app, other):
    """Sample live file ownership without opening the private database."""
    fds = Path(f'/proc/{app.process.pid}/fd')
    names = []
    for fd in fds.iterdir():
        try:
            names.append(os.readlink(fd))
        except FileNotFoundError:
            continue  # A transient CLI connection finished.
    check(str(app.db) in names and not any(n.startswith(str(other.root) + '/') for n in names),
          'unexpected database ownership')
    endpoint = os.stat(app.address)
    check(stat.S_ISSOCK(endpoint.st_mode) and stat.S_IMODE(endpoint.st_mode) == 0o600,
          'private control socket')
    return endpoint.st_dev, endpoint.st_ino


def change(app, desired, revision):
    result = app.call('module', 'set', '--module', 'example.transform', '--desired', desired,
                      '--expected-revision', str(revision), '--operation-id', 'change-' + desired,
                      '--wait-ms', '3000')
    check(result['effective'] and result['state'] == 'succeeded', 'module selection')


def write(app, label, revision):
    op = app.window() + secrets.token_hex(16)
    text = f'{label}-{revision}'
    value = app.put(op, 'same', text, str(revision - 1))
    check(value == dict(record_id='same', text=text.upper(), revision=str(revision)), 'returned write')
    return op, value


def verify(app, writes):
    target = dict(record_id='same')
    result = app.call('query', 'invoke', '--query', 'example.transform.get',
                      '--contract-version', '1.0.0', '--input', '-', payload=target)
    check(result == writes[-1][1], 'wrong current value')
    for op, expected in writes:
        r = app.call('command', 'result', '--command', command['command_id'], '--operation-id', op,
                     '--input', '-', payload=target)
        check(r['operation_id'] == op and r['outcome'] == 'succeeded' and r['value'] == expected,
              'wrong receipt')


def trial(slots, receipts, side, label):
    victim, peer = slots[side], slots[label]
    saved, writes = receipts[side], receipts[label]
    peer_revision = '3' if writes else '1'
    phases = []
    with peer.running():
        original = peer.call('status')
        socket = inspect(peer, victim)
        check(len(original['runtime']) == 1 and original['runtime'][0]['module_id'] == 'example.transform',
              'default modules')
        check(original['modules'][0]['revision'] == peer_revision, 'peer selection')
        if writes:
            verify(peer, writes)

        def observe(phase):
            status = peer.call('status')
            check(all(status[k] == original[k] for k in ('host_epoch', 'storage_identity', 'owner_term',
                  'generation', 'modules', 'runtime')) and inspect(peer, victim) == socket, 'peer changed')
            writes.append(write(peer, label, len(writes) + 1))
            verify(peer, writes)
            phases.append(phase)

        with suppress(Interrupt), victim.running():
            child = victim.process
            first = victim.call('status')
            check(first['storage_identity'] != original['storage_identity'] and
                  first['host_epoch'] != original['host_epoch'] and inspect(victim, peer) != socket,
                  'shared deployment')
            if saved:
                verify(victim, saved)
            saved.append(write(victim, side, len(saved) + 1))
            observe('both')
            check(saved[0][0].split('.')[0] != writes[0][0].split('.')[0], 'shared window')
            for app, foreign in ((victim, writes), (peer, saved)):
                result = app.rpc('command.invoke', dict(command, operation_id=foreign[0][0],
                                 input=dict(record_id='foreign', expected_revision='0', text='other')))
                check(not result['ok'] and result['error']['code'] == 'CONFLICT' and
                      result['error']['reason'] == 'operation.epoch-expired', 'cross-slot command')
                app.call('query', 'invoke', '--query', 'example.transform.get', '--contract-version', '1.0.0',
                         '--input', '-', payload=dict(record_id='foreign'), error='NOT_FOUND')
            change(victim, 'disabled', 1)
            observe('disabled')
            raise Interrupt()
        check(child.returncode == -signal.SIGKILL, 'wrong exit')
        observe('killed')
        with victim.running('--recovery'):
            recovery = victim.call('status')
            check(recovery['recovery'] and recovery['storage_identity'] == first['storage_identity']
                  and recovery['modules'][0]['desired'] == 'disabled', 'recovery view')
            observe('recovery')
        with victim.running():
            restored = victim.call('status')
            check(not restored['recovery'] and restored['storage_identity'] == first['storage_identity']
                  and len({r['host_epoch'] for r in (first, recovery, restored)}) == 3
                  and restored['modules'][0]['desired'] == 'disabled' and inspect(victim, peer) != socket,
                  'wrong restored selection or instance')
            change(victim, 'enabled', 2)
            verify(victim, saved)
            saved.append(write(victim, side, len(saved) + 1))
            observe('resumed')
            verify(victim, saved)
        observe('stopped')
    # Start the previously uninterrupted peer alone and check all old receipts.
    with peer.running():
        restarted = peer.call('status')
        check(restarted['storage_identity'] == original['storage_identity'] and
              restarted['host_epoch'] != original['host_epoch'] and
              restarted['modules'][0]['revision'] == peer_revision, 'wrong peer after restart')
        verify(peer, writes)
    return dict(interrupted=side, peer_phases=phases, peer_receipts=len(writes),
                recovered_receipts=len(saved), foreign_rejections=2, peer_restarted=True)


if __name__ == '__main__':
    with tempfile.TemporaryDirectory(prefix='peer-') as directory:
        # Swap roles on the same stores. Both use the same app, module,
        # relative DB name, control operation names and business key.
        slots = {name: Host(Path(directory)/name, HERE/'fons') for name in ('left', 'right')}
        receipts = {name:[] for name in slots}
        results = [trial(slots, receipts, 'left', 'right'), trial(slots, receipts, 'right', 'left')]
    hashes = {name:hashlib.sha256((HERE/name).read_bytes()).hexdigest()
              for name in ('fons', 'native.py', 'peer.py')}
    print(json.dumps(dict(schema='fons.peer-client/v1', sha256=hashes, trials=results), sort_keys=True))
