"""Exercise Windows placement without treating a simulated volume as native evidence."""

from copy import deepcopy
import json
from pathlib import Path
from types import SimpleNamespace
import tempfile
import unittest
from unittest.mock import patch

import ci_workspace_storage as storage


class WorkspaceStorageTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = Path(folder.name).resolve()
        self.runner = root / 'runner data'
        self.system = root / 'system'
        self.runner.mkdir()
        self.system.mkdir()
        self.env = dict(TMP='old', TEMP='old', GOTMPDIR='build-cache', GOMAXPROCS='4')
        self.report = {}

        def role(path):
            self.assertTrue(path.is_dir())
            if path.is_relative_to(self.runner):
                return storage.RUNNER.copy()
            self.assertTrue(path.is_relative_to(self.system))
            return storage.SYSTEM.copy()

        self.client = SimpleNamespace(volume_role=role)
        native = SimpleNamespace(runner_directory=lambda: self.runner, winclient=self.client)
        self.probes = []

        def probe(path):
            self.probes.append(role(path))
            return [100] * 256

        tools = dict(native=native, sync_probe=probe)
        self.enterContext(patch.object(storage.runpy, 'run_path', return_value=tools))
        self.enterContext(patch.object(storage.tempfile, 'gettempdir', return_value=str(self.system)))

    def test_default_has_no_placement_or_extra_probes(self):
        with storage.environments(False, self.env, self.report) as children:
            self.assertEqual(children, {'sqlite': self.env, 'postgres': self.env})
        self.assertEqual(self.report, {})
        self.assertFalse(self.probes)

    def test_fresh_child_directories_and_no_parent_change(self):
        with storage.environments(True, self.env, self.report) as children:
            self.assertEqual(len(self.probes), 2)
            self.assertEqual(set(children), {'sqlite', 'postgres'})
            roots = [Path(env['TMP']) for env in children.values()]
            self.assertNotEqual(*roots)
            for path, child in zip(roots, children.values(), strict=True):
                self.assertTrue(path.is_relative_to(self.runner))
                self.assertEqual(child, dict(self.env, TMP=str(path), TEMP=str(path), GOTMPDIR=str(path)))
                (path / 'db').touch()
        self.assertEqual(self.env, dict(TMP='old', TEMP='old', GOTMPDIR='build-cache', GOMAXPROCS='4'))
        self.assertFalse(any(self.runner.iterdir()))
        self.assertFalse(any(self.system.iterdir()))
        self.assertNotIn('runner data', json.dumps(self.report))
        self.assertEqual(self.probes, [storage.SYSTEM, storage.RUNNER, storage.RUNNER, storage.SYSTEM])

    def test_failed_workload_keeps_observations_and_propagates_error(self):
        with self.assertRaisesRegex(RuntimeError, 'drain'):
            with storage.environments(True, self.env, self.report):
                raise RuntimeError('drain')
        storage.validate(self.report['lifecycle_storage'])
        self.assertFalse(any(self.runner.iterdir()))

    def test_same_drive_refused_before_measurement(self):
        self.client.volume_role = lambda path: storage.RUNNER
        with self.assertRaises(ValueError):
            with storage.environments(True, self.env, self.report):
                self.fail('invalid storage')
        self.assertFalse(self.probes)

    def test_rejects_a_misplaced_child_and_cleans_up(self):
        role = self.client.volume_role
        self.client.volume_role = lambda path: storage.SYSTEM if path.name == 'postgres' else role(path)
        with self.assertRaises(ValueError):
            with storage.environments(True, self.env, self.report):
                self.fail('misplaced lifecycle child')
        self.assertFalse(any(self.runner.iterdir()))
        self.assertFalse(self.probes)

    def test_incomplete_or_changed_observations_fail(self):
        with storage.environments(True, self.env, self.report):
            pass
        with self.assertRaises(ValueError):
            storage.validate(None)
        for modify in (
            lambda d: d['profiles'].pop('sqlite'),
            lambda d: d['profiles'].update(postgres=storage.SYSTEM),
            lambda d: d['profiles']['sqlite'].update(system=0),
            lambda d: d['probes'].pop(),
            lambda d: d['probes'][0].update(volume=storage.RUNNER),
            lambda d: d['probes'][1]['write_and_sync_ns'].pop(),
            lambda d: d['probes'][2]['write_and_sync_ns'].__setitem__(0, 0),
            lambda d: d['probes'][3].update(path='private'),
        ):
            altered = deepcopy(self.report['lifecycle_storage'])
            modify(altered)
            with self.assertRaises(ValueError):
                storage.validate(altered)
