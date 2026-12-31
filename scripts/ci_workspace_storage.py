"""Windows F3 lifecycle fixtures. Keep the selected drive independent of observed timings."""

from contextlib import contextmanager
from pathlib import Path
import runpy
import tempfile


ROOT = Path(__file__).resolve().parents[1]
SYSTEM = dict(filesystem='NTFS', system=True, runner=False)
RUNNER = dict(filesystem='NTFS', system=False, runner=True)
PROFILES = ('sqlite', 'postgres')


def matches(role, expected):
    return (role == expected and type(role['system']) is bool and type(role['runner']) is bool)


def validate(data):
    if not isinstance(data, dict) or set(data) != {'profiles', 'probes'}:
        raise ValueError('missing lifecycle storage observations')
    roles = data['profiles']
    if (not isinstance(roles, dict) or set(roles) != set(PROFILES)
            or not all(matches(role, RUNNER) for role in roles.values())):
        raise ValueError('unexpected lifecycle volume')
    probes = data['probes']
    if not isinstance(probes, list) or len(probes) != 4:
        raise ValueError('incomplete lifecycle storage comparison')
    for row, expected in zip(probes, (SYSTEM, RUNNER, RUNNER, SYSTEM), strict=True):
        if (not isinstance(row, dict) or set(row) != {'volume', 'write_and_sync_ns'}
                or not matches(row['volume'], expected)):
            raise ValueError('unexpected storage probe')
        times = row['write_and_sync_ns']
        if not isinstance(times, list) or len(times) != 256 or not all(type(t) is int and t > 0 for t in times):
            raise ValueError('missing write and sync samples')


@contextmanager
def environments(enabled, env, report):
    """Supply fresh child directories only for the two native lifecycle processes."""
    if not enabled:
        yield {profile: env for profile in PROFILES}
        return
    # Reuse the F2a volume checks and 4 KiB sync probe without running a second workload.
    tools = runpy.run_path(str(ROOT / 'tests/f2a/volumes.py'))
    native = tools['native']
    runner = native.runner_directory()
    system = Path(tempfile.gettempdir()).resolve(strict=True)
    role = native.winclient.volume_role
    if system.is_relative_to(ROOT) or system == runner or role(system) != SYSTEM:
        raise ValueError('separate system and runner NTFS volumes required')
    data = report['lifecycle_storage'] = dict(profiles={}, probes=[])

    def probe(parent):
        with tempfile.TemporaryDirectory(dir=parent) as directory:
            root = Path(directory).resolve(strict=True)
            if root.parent != parent:
                raise ValueError('unexpected probe directory')
            data['probes'].append(dict(volume=role(root), write_and_sync_ns=tools['sync_probe'](root)))

    with tempfile.TemporaryDirectory(prefix='f3-life-', dir=runner) as directory:
        base = Path(directory).resolve(strict=True)
        if base.parent != runner or base.is_relative_to(ROOT):
            raise ValueError('unexpected lifecycle directory')
        children = {}
        for profile in PROFILES:
            child = base / profile
            child.mkdir()
            data['profiles'][profile] = role(child)
            if child.resolve(strict=True) != child or data['profiles'][profile] != RUNNER:
                raise ValueError('unexpected lifecycle storage')
            children[profile] = dict(env, TMP=str(child), TEMP=str(child), GOTMPDIR=str(child))
        probe(system)
        probe(runner)
        try:
            yield children
        finally:
            probe(runner)
            probe(system)
    validate(data)
